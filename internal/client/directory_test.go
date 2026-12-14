package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTTPDirectoryClientBatchingAndToken(t *testing.T) {
	var requests int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.Header.Get("X-Service-Token") != "svc-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/organizations" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		idsParam := r.URL.Query().Get("ids")
		parts := strings.Split(idsParam, ",")
		if len(parts) > 500 {
			t.Errorf("batch size exceeded 500: got %d", len(parts))
		}
		var orgs []Organization
		for i, p := range parts {
			orgs = append(orgs, Organization{ID: int64(i + 1), Name: "Org " + p})
		}
		// Вернём реальные ID из query для точной проверки
		orgs = orgs[:0]
		for _, p := range parts {
			var id int64
			_ = json.Unmarshal([]byte(p), &id)
			orgs = append(orgs, Organization{ID: id, Name: "Org " + p})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"organizations": orgs})
	}))
	defer srv.Close()

	c := NewHTTPDirectoryClient(srv.URL, "svc-token")

	// Пустой список не должен делать HTTP-запросов
	empty, err := c.GetOrganizationsByIDs(context.Background(), nil)
	if err != nil || len(empty) != 0 || atomic.LoadInt32(&requests) != 0 {
		t.Fatalf("expected 0 requests for empty ids, got reqs=%d err=%v", requests, err)
	}

	// 1050 уникальных ID (+ дубликаты и нули) -> 3 батча (500 + 500 + 50)
	ids := make([]int64, 0, 1060)
	for i := int64(1); i <= 1050; i++ {
		ids = append(ids, i)
	}
	ids = append(ids, 1, 2, 0, -5)

	got, err := c.GetOrganizationsByIDs(context.Background(), ids)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1050 {
		t.Fatalf("len(got) = %d, want 1050", len(got))
	}
	if atomic.LoadInt32(&requests) != 3 {
		t.Fatalf("requests = %d, want 3", requests)
	}
}

func TestHTTPDirectoryClientUnavailableError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewHTTPDirectoryClient(srv.URL, "tok")
	_, err := c.GetUsersByIDs(context.Background(), []int64{1})
	if !errors.Is(err, ErrDirectoryUnavailable) {
		t.Fatalf("err = %v, want ErrDirectoryUnavailable", err)
	}
}
