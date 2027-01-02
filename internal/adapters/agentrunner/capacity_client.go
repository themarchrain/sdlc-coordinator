package agentrunner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.uber.org/zap"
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

// ReleaseCapacity 释放指定 run 的容量占用并返回 Runner 是否实际释放。
func (c *Client) ReleaseCapacity(ctx context.Context, runID string) (bool, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return false, errors.New("run id is required for capacity release")
	}
	var response struct {
		Released *bool `json:"released"`
	}
	if err := c.doWithClient(ctx, c.capacityReleaseHTTP, http.MethodPost, "/internal/capacity/release", map[string]string{"run_id": runID}, &response); err != nil {
		return false, err
	}
	if response.Released == nil {
		return false, fmt.Errorf("decode agent runner capacity release response: missing released field")
	}
	if !*response.Released {
		c.logger.Warn("runner capacity release returned released=false", zap.String("run_id", runID))
	}
	return *response.Released, nil
}
