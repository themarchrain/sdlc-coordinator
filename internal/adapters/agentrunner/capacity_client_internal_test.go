package agentrunner

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type trackingBody struct {
	reader io.Reader
	read   int
}

func (b *trackingBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.read += n
	return n, err
}

func (b *trackingBody) Close() error { return nil }

type trackingTransport struct {
	body *trackingBody
}

func (t *trackingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       t.body,
	}, nil
}

func TestDoWithClientDrainsResponseBodyWithoutOutput(t *testing.T) {
	body := &trackingBody{reader: bytes.NewReader(bytes.Repeat([]byte("x"), 128<<10))}
	client := NewClient("http://agent-runner:8090", &http.Client{Transport: &trackingTransport{body: body}})
	if err := client.doWithClient(context.Background(), client.http, http.MethodPost, "/internal/capacity/release", nil, nil); err != nil {
		t.Fatalf("doWithClient: %v", err)
	}
	if body.read == 0 {
		t.Fatal("successful response body with nil output was not drained")
	}
	if body.read > 64<<10 {
		t.Fatalf("response body drain read %d bytes, want at most %d", body.read, 64<<10)
	}
}

func TestReleaseCapacityLogsFalseResult(t *testing.T) {
	core, observed := observer.New(zap.WarnLevel)
	body := &trackingBody{reader: bytes.NewReader([]byte(`{"released":false}`))}
	client := NewClient("http://agent-runner:8090", &http.Client{Transport: &trackingTransport{body: body}}).WithLogger(zap.New(core))
	if _, err := client.ReleaseCapacity(context.Background(), "run-release"); err != nil {
		t.Fatalf("release capacity: %v", err)
	}
	entries := observed.All()
	if len(entries) != 1 || entries[0].Level != zap.WarnLevel {
		t.Fatalf("release false logs = %+v, want one warning", entries)
	}
	fields := entries[0].ContextMap()
	if fields["run_id"] != "run-release" {
		t.Fatalf("release false log fields = %+v, want run_id=run-release", fields)
	}
}

func TestClientDerivesCapacityTimeoutsWithoutChangingOperationTimeout(t *testing.T) {
	client := NewClient("http://agent-runner:8090", nil)
	if client.http.Timeout != defaultHTTPTimeout || defaultHTTPTimeout != 30*time.Second {
		t.Fatalf("execution client timeout = %v, want 30s", client.http.Timeout)
	}
	if client.capacityCheckHTTP.Timeout != 3*time.Second {
		t.Fatalf("capacity check timeout = %v, want 3s", client.capacityCheckHTTP.Timeout)
	}
	if client.capacityReleaseHTTP.Timeout != 5*time.Second {
		t.Fatalf("capacity release timeout = %v, want 5s", client.capacityReleaseHTTP.Timeout)
	}

	workspace := NewWorkspaceClient("http://agent-runner:8090", "token", nil)
	if workspace.http.Timeout != workspaceOperationTimeout || workspaceOperationTimeout != 3*time.Minute {
		t.Fatalf("workspace client timeout = %v, want 3m", workspace.http.Timeout)
	}
	if workspace.capacityCheckHTTP.Timeout != 3*time.Second || workspace.capacityReleaseHTTP.Timeout != 5*time.Second {
		t.Fatalf("workspace client capacity timeouts = %v / %v", workspace.capacityCheckHTTP.Timeout, workspace.capacityReleaseHTTP.Timeout)
	}
}
