package service

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go_tko_service/internal/repository"
)

type WeighingPhotoStorage interface {
	UploadPhoto(ctx context.Context, objectKey string, data []byte, contentType string) error
	GetPhoto(ctx context.Context, objectKey string) (io.ReadCloser, int64, string, error)
	DeletePhoto(ctx context.Context, objectKey string) error
}

type MinioService struct {
	client      *minio.Client
	bucket      string
	bucketReady atomic.Bool
}

func NewMinioService(endpoint, accessKeyID, secretAccessKey string, useSSL bool, bucket string) (*MinioService, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		return nil, nil
	}
	if after, ok := strings.CutPrefix(ep, "https://"); ok {
		ep = after
		useSSL = true
	} else if after, ok := strings.CutPrefix(ep, "http://"); ok {
		ep = after
	}
	ep = strings.TrimRight(ep, "/")

	bucket = strings.TrimSpace(bucket)
	if bucket == "" {
		bucket = "tko-weighing"
	}

	client, err := minio.New(ep, &minio.Options{
		Creds:  credentials.NewStaticV4(accessKeyID, secretAccessKey, ""),
		Secure: useSSL,
	})
	if err != nil {
		return nil, err
	}

	svc := &MinioService{client: client, bucket: bucket}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := svc.ensureBucket(ctx); err != nil {
		slog.Warn("Не удалось подготовить бакет MinIO при старте, повторим при загрузке", "bucket", bucket, "error", err)
	}

	return svc, nil
}

func (s *MinioService) ensureBucket(ctx context.Context) error {
	if s.bucketReady.Load() {
		return nil
	}
	exists, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return err
	}
	if !exists {
		if err := s.client.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{}); err != nil {
			// Гонка параллельных вызовов: перепроверяем существование
			if ok, checkErr := s.client.BucketExists(ctx, s.bucket); checkErr != nil || !ok {
				return err
			}
		} else {
			slog.Info("Создан бакет MinIO", "bucket", s.bucket)
		}
	}
	s.bucketReady.Store(true)
	return nil
}

func (s *MinioService) UploadPhoto(ctx context.Context, objectKey string, data []byte, contentType string) error {
	if err := s.ensureBucket(ctx); err != nil {
		return err
	}
	_, err := s.client.PutObject(ctx, s.bucket, objectKey, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{
		ContentType: contentType,
	})
	return err
}

func (s *MinioService) GetPhoto(ctx context.Context, objectKey string) (io.ReadCloser, int64, string, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, objectKey, minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, "", err
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		resp := minio.ToErrorResponse(err)
		if resp.Code == "NoSuchKey" || resp.Code == "NoSuchBucket" || resp.StatusCode == 404 {
			return nil, 0, "", repository.ErrNotFound
		}
		return nil, 0, "", err
	}
	ct := info.ContentType
	if ct == "" {
		ct = "image/jpeg"
	}
	return obj, info.Size, ct, nil
}

func (s *MinioService) DeletePhoto(ctx context.Context, objectKey string) error {
	return s.client.RemoveObject(ctx, s.bucket, objectKey, minio.RemoveObjectOptions{})
}
