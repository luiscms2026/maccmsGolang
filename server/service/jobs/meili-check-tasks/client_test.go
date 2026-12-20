package meilichecktasks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilihttp"
)

// TestListTasksDecodesResults verifies the transport hits GET /tasks with the
// indexUids and limit query params and decodes uid/status/type/error verbatim.
func TestListTasksDecodesResults(t *testing.T) {
	var gotPath, gotAccept, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		gotAccept = r.Header.Get("Accept")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[
			{"uid":1,"indexUid":"content_zh-hans","status":"succeeded","type":"documentAdditionOrUpdate"},
			{"uid":2,"indexUid":"content_zh-hans","status":"failed","type":"documentAdditionOrUpdate","error":{"code":"index_primary_key_multiple_candidates_found"}}
		]}`))
	}))
	defer srv.Close()

	l := &HTTPTaskLister{baseURL: srv.URL, apiKey: "secret", http: srv.Client()}
	tasks, err := l.ListTasks(context.Background(), "content_zh-hans", 100)
	if err != nil {
		t.Fatalf("ListTasks err = %v, want nil", err)
	}
	if len(tasks) != 2 {
		t.Fatalf("len(tasks) = %d, want 2", len(tasks))
	}
	if tasks[0].UID != 1 || tasks[0].Status != "succeeded" {
		t.Fatalf("tasks[0] = %+v, want uid 1 succeeded", tasks[0])
	}
	if tasks[1].UID != 2 || tasks[1].Status != "failed" || tasks[1].Type != "documentAdditionOrUpdate" {
		t.Fatalf("tasks[1] = %+v, want uid 2 failed", tasks[1])
	}
	if string(tasks[1].Error) != `{"code":"index_primary_key_multiple_candidates_found"}` {
		t.Fatalf("tasks[1].Error = %s, want verbatim error object", tasks[1].Error)
	}
	if !strings.HasPrefix(gotPath, "/tasks?indexUids=content_zh-hans&limit=100") {
		t.Fatalf("path = %q, want /tasks?indexUids=content_zh-hans&limit=100", gotPath)
	}
	if gotAccept != "application/json" {
		t.Fatalf("Accept = %q, want application/json", gotAccept)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("Authorization = %q, want Bearer secret", gotAuth)
	}
}

// TestListTasksNoAuthWithoutKey: no API key → no Authorization header.
func TestListTasksNoAuthWithoutKey(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	l := &HTTPTaskLister{baseURL: srv.URL, http: srv.Client()}
	if _, err := l.ListTasks(context.Background(), "content_zh-hans", 100); err != nil {
		t.Fatalf("ListTasks err = %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("Authorization = %q, want empty", gotAuth)
	}
}

// TestListTasksEmptyResults: no results → empty slice, no error.
func TestListTasksEmptyResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	l := &HTTPTaskLister{baseURL: srv.URL, http: srv.Client()}
	tasks, err := l.ListTasks(context.Background(), "content_zh-hans", 100)
	if err != nil {
		t.Fatalf("ListTasks err = %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("len(tasks) = %d, want 0", len(tasks))
	}
}

// TestListTasksNon200FailsClosed: non-2xx status → error by status code alone.
func TestListTasksNon200FailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"index not found"}`, http.StatusNotFound)
	}))
	defer srv.Close()

	l := &HTTPTaskLister{baseURL: srv.URL, http: srv.Client()}
	_, err := l.ListTasks(context.Background(), "content_zh-hans", 100)
	if err == nil {
		t.Fatalf("err = nil, want fail-closed error")
	}
	if !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %q, want it to carry the status code", err)
	}
}

// TestListTasksUndecodableFailsClosed: 2xx but non-JSON body → error.
func TestListTasksUndecodableFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()

	l := &HTTPTaskLister{baseURL: srv.URL, http: srv.Client()}
	if _, err := l.ListTasks(context.Background(), "content_zh-hans", 100); err == nil {
		t.Fatalf("err = nil, want fail-closed error")
	}
}

// TestListTasksUnreachableFailsClosed: connection refused → error.
func TestListTasksUnreachableFailsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // now nothing listens

	l := &HTTPTaskLister{baseURL: url, http: &http.Client{}}
	if _, err := l.ListTasks(context.Background(), "content_zh-hans", 100); err == nil {
		t.Fatalf("err = nil, want fail-closed error")
	}
}

// TestNewHTTPTaskListerDefaults: zero config targets the meilihttp default base
// URL (verified through baseURL, not a live request).
func TestNewHTTPTaskListerDefaults(t *testing.T) {
	l := NewHTTPTaskLister(meilihttp.Config{})
	if l.baseURL != "http://127.0.0.1:7700" {
		t.Fatalf("baseURL = %q, want http://127.0.0.1:7700", l.baseURL)
	}
	if l.apiKey != "" {
		t.Fatalf("apiKey = %q, want empty", l.apiKey)
	}
	if l.http == nil {
		t.Fatalf("http client = nil, want built from defaults")
	}
}
