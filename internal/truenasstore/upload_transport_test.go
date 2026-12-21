package truenasstore

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHTTPFileUploaderMultipartOrderAndJobWait(t *testing.T) {
	var gotAuth string
	var gotParts []string
	var gotData string
	var gotFile []byte

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_upload" || r.Method != http.MethodPost {
			http.Error(w, "bad path", http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(part)
			gotParts = append(gotParts, part.FormName())
			switch part.FormName() {
			case "data":
				gotData = string(b)
			case "file":
				gotFile = b
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"job_id":777}`))
	}))
	defer srv.Close()

	caller := &fakeContainerCaller{
		reply: func(method string, params any) (json.RawMessage, error) {
			if method != "core.get_jobs" {
				t.Fatalf("unexpected method: %s", method)
			}
			return json.RawMessage(`[{"id":777,"state":"SUCCESS","error":""}]`), nil
		},
	}

	uploader := &httpFileUploader{
		baseURL:    srv.URL,
		apiKey:     "test-api-key",
		httpClient: srv.Client(),
		caller:     caller,
	}
	store := New(nil, caller)
	store.uploader = uploader

	payload := []byte("seed-iso-bytes")
	if err := store.PutContainerFile(context.Background(), "/mnt/Apps/seed.iso", payload, 0o600); err != nil {
		t.Fatalf("PutContainerFile failed: %v", err)
	}
	if gotAuth != "Bearer test-api-key" {
		t.Fatalf("Authorization = %q, want Bearer test-api-key", gotAuth)
	}
	if len(gotParts) != 2 || gotParts[0] != "data" || gotParts[1] != "file" {
		t.Fatalf("multipart part order = %v, want [data file]", gotParts)
	}
	if !strings.Contains(gotData, `"method":"filesystem.put"`) || !strings.Contains(gotData, `"/mnt/Apps/seed.iso"`) {
		t.Fatalf("unexpected data part JSON: %s", gotData)
	}
	if string(gotFile) != string(payload) {
		t.Fatalf("uploaded file bytes = %q, want %q", string(gotFile), string(payload))
	}
}
