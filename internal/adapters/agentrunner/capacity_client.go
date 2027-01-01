package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func (c *Client) CheckCapacity(ctx context.Context) (bool, error) {
	var response struct {
		Busy      *bool  `json:"busy"`
		State     string `json:"state"`
		ExpiresAt string `json:"expires_at,omitempty"`
	}
	if err := c.doWithClient(ctx, c.capacityCheckHTTP, http.MethodGet, "/internal/capacity", nil, &response); err != nil {
		return false, err
	}
	if response.Busy == nil {
		return false, fmt.Errorf("decode agent runner capacity response: missing busy field")
	}
	return *response.Busy, nil
}

func (c *Client) ReleaseCapacity(ctx context.Context, runID string) error {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return errors.New("run id is required for capacity release")
	}
	return c.doWithClient(ctx, c.capacityReleaseHTTP, http.MethodPost, "/internal/capacity/release", map[string]string{"run_id": runID}, nil)
}
