package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	directoryMaxBatchSize = 500
	directoryTimeout      = 5 * time.Second
	serviceTokenHeader    = "X-Service-Token"
)

// ErrDirectoryUnavailable возвращается при сетевой ошибке, таймауте или 5xx/некорректном ответе directory_service.
var ErrDirectoryUnavailable = errors.New("directory service unavailable")

// Organization описывает организацию из ответа go_directory_document_flow.
type Organization struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	FullName *string `json:"full_name"`
	Type     string  `json:"type"`
	ParentID *int64  `json:"parent_id"`
	Deleted  bool    `json:"deleted"`
}

// User описывает пользователя из ответа go_directory_document_flow.
type User struct {
	ID         int64   `json:"id"`
	Login      string  `json:"login"`
	Lastname   string  `json:"lastname"`
	Firstname  string  `json:"firstname"`
	Patronymic *string `json:"patronymic"`
	Deleted    bool    `json:"deleted"`
}

// DirectoryClient абстрагирует запросы к сервису справочников (удобно мокать в тестах).
type DirectoryClient interface {
	GetOrganizationsByIDs(ctx context.Context, ids []int64) (map[int64]Organization, error)
	GetUsersByIDs(ctx context.Context, ids []int64) (map[int64]User, error)
}

type HTTPDirectoryClient struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

func NewHTTPDirectoryClient(baseURL, serviceToken string) *HTTPDirectoryClient {
	return &HTTPDirectoryClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   serviceToken,
		httpClient: &http.Client{
			Timeout: directoryTimeout,
		},
	}
}

type organizationsPayload struct {
	Organizations []Organization `json:"organizations"`
}

type usersPayload struct {
	Users []User `json:"users"`
}

func (c *HTTPDirectoryClient) GetOrganizationsByIDs(ctx context.Context, ids []int64) (map[int64]Organization, error) {
	unique := dedupPositiveIDs(ids)
	result := make(map[int64]Organization, len(unique))
	if len(unique) == 0 {
		return result, nil
	}

	for start := 0; start < len(unique); start += directoryMaxBatchSize {
		end := min(start+directoryMaxBatchSize, len(unique))
		var payload organizationsPayload
		if err := c.fetchBatch(ctx, "/organizations", unique[start:end], &payload); err != nil {
			return nil, err
		}
		for _, org := range payload.Organizations {
			result[org.ID] = org
		}
	}
	return result, nil
}

func (c *HTTPDirectoryClient) GetUsersByIDs(ctx context.Context, ids []int64) (map[int64]User, error) {
	unique := dedupPositiveIDs(ids)
	result := make(map[int64]User, len(unique))
	if len(unique) == 0 {
		return result, nil
	}

	for start := 0; start < len(unique); start += directoryMaxBatchSize {
		end := min(start+directoryMaxBatchSize, len(unique))
		var payload usersPayload
		if err := c.fetchBatch(ctx, "/users", unique[start:end], &payload); err != nil {
			return nil, err
		}
		for _, user := range payload.Users {
			result[user.ID] = user
		}
	}
	return result, nil
}

func (c *HTTPDirectoryClient) fetchBatch(ctx context.Context, path string, ids []int64, target any) error {
	if c.baseURL == "" {
		return fmt.Errorf("%w: empty DIRECTORY_URL", ErrDirectoryUnavailable)
	}

	urlStr := c.baseURL + path + "?ids=" + joinIDs(ids)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return fmt.Errorf("%w: build request: %v", ErrDirectoryUnavailable, err)
	}
	if c.token != "" {
		req.Header.Set(serviceTokenHeader, c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDirectoryUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: status %d", ErrDirectoryUnavailable, resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("%w: decode response: %v", ErrDirectoryUnavailable, err)
	}
	return nil
}

func dedupPositiveIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}
