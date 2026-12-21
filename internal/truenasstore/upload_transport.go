package truenasstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

type fileUploader interface {
	UploadFile(ctx context.Context, targetPath string, content []byte, mode int) error
}

type httpFileUploader struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
	caller     jobCaller
}

func newHTTPFileUploader(cfg Config, caller jobCaller) *httpFileUploader {
	hostPort := strings.TrimSpace(cfg.Host)
	if cfg.Port > 0 {
		hostPort = net.JoinHostPort(hostPort, strconv.Itoa(cfg.Port))
	}
	return &httpFileUploader{
		baseURL:    "https://" + hostPort,
		apiKey:     cfg.APIKey,
		httpClient: &http.Client{Timeout: 60 * time.Second},
		caller:     caller,
	}
}

type uploadJobResponse struct {
	JobID int `json:"job_id"`
}

type uploadJobStatus struct {
	ID    int    `json:"id"`
	State string `json:"state"`
	Error string `json:"error"`
}

// UploadFile uploads content via TrueNAS's multipart /_upload endpoint for
// uploadable jobs such as filesystem.put ("data" part first, "file" part second)
// and waits for the resulting middleware job to reach SUCCESS.
func (u *httpFileUploader) UploadFile(ctx context.Context, targetPath string, content []byte, mode int) error {
	if u == nil || u.httpClient == nil || u.caller == nil {
		return errors.New("TrueNAS HTTP uploader is not configured")
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	payloadJSON, err := json.Marshal(map[string]any{
		"method": "filesystem.put",
		"params": []any{
			targetPath,
			map[string]any{
				"append": false,
				"mode":   mode,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal filesystem.put payload: %w", err)
	}

	dataPart, err := mw.CreateFormField("data")
	if err != nil {
		return err
	}
	if _, err := dataPart.Write(payloadJSON); err != nil {
		return err
	}

	filePart, err := mw.CreateFormFile("file", path.Base(targetPath))
	if err != nil {
		return err
	}
	if _, err := filePart.Write(content); err != nil {
		return err
	}
	if err := mw.Close(); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(u.baseURL, "/")+"/_upload", &body)
	if err != nil {
		return fmt.Errorf("build /_upload request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+u.apiKey)

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("POST /_upload: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read /_upload response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("/_upload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var jobResp uploadJobResponse
	if err := json.Unmarshal(respBytes, &jobResp); err != nil || jobResp.JobID <= 0 {
		return fmt.Errorf("decode /_upload job_id (%q): %w", string(respBytes), err)
	}

	return u.waitForJob(ctx, jobResp.JobID)
}

func (u *httpFileUploader) waitForJob(ctx context.Context, jobID int) error {
	for {
		raw, err := u.caller.CallAndWait(ctx, "core.get_jobs", []any{
			[][]any{{"id", "=", jobID}},
		})
		if err != nil {
			return fmt.Errorf("poll filesystem.put job %d: %w", jobID, err)
		}
		var jobs []uploadJobStatus
		if err := json.Unmarshal(raw, &jobs); err != nil {
			return fmt.Errorf("decode core.get_jobs for %d: %w", jobID, err)
		}
		if len(jobs) == 0 {
			return fmt.Errorf("filesystem.put job %d not found", jobID)
		}
		switch jobs[0].State {
		case "SUCCESS":
			return nil
		case "FAILED", "ABORTED":
			return fmt.Errorf("filesystem.put job %d %s: %s", jobID, jobs[0].State, jobs[0].Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
