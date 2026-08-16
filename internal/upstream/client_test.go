package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchRetriesFiveHundred(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("1.2.3.4:443:user:pass"))
	}))
	defer srv.Close()
	c := New(srv.URL, "secret", 1000, 1)
	got, err := c.Fetch(context.Background(), FetchParams{Num: 1, Country: "US"})
	if err != nil || len(got) != 1 || calls.Load() != 2 {
		t.Fatalf("got=%v err=%v calls=%d", got, err, calls.Load())
	}
}

func TestFetchDoesNotRetryEmptySuccess(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	c := New(srv.URL, "secret", 1000, 2)
	if _, err := c.Fetch(context.Background(), FetchParams{Num: 1}); err == nil {
		t.Fatal("expected unavailable error")
	}
	if calls.Load() != 1 {
		t.Fatalf("200 empty response was retried %d times", calls.Load())
	}
}

func TestFetchTimeoutIsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
	}))
	defer srv.Close()
	c := New(srv.URL, "secret", 5, 0)
	if _, err := c.Fetch(context.Background(), FetchParams{Num: 1}); err == nil {
		t.Fatal("expected timeout error")
	}
}
