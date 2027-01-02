package runnerpool

import (
	"errors"
	"fmt"
	"sort"

	runnerendpoint "sdlc-coordinator/internal/runnerpool/endpoint"
)

// 启动校验的失败类别（errors.Is 可判）；错误信息附带租户 ID 与端点值便于排障。
var (
	// ErrSharedEndpoint 同一端点被登记或指派给多个租户。
	ErrSharedEndpoint = errors.New("runner endpoint assigned to multiple tenants")
	// ErrMissingTenant 指派引用了不存在的租户（孤儿行：租户已删或数据漂移）。
	ErrMissingTenant = errors.New("runner assignment references missing tenant")
	// ErrInvalidEndpointURL 端点非绝对 http(s) URL 或缺 host。
	ErrInvalidEndpointURL = runnerendpoint.ErrInvalidEndpointURL
)

// AssignmentShape 是启动校验输入的租户中立形态（调用方从控制面行投影）。
type AssignmentShape struct {
	TenantID    uint
	EndpointURL string
}

// NormalizeEndpointURL 把端点归一化为小写 scheme/host 并去掉路径末尾斜杠。
func NormalizeEndpointURL(raw string) (string, error) {
	return runnerendpoint.Normalize(raw)
}

// ValidateAssignments 校验已存在的 runner 实例行（启动校验，
// fail-fast 与 ErrControlPlaneNotConfigured 同风格）。任一命中即拒绝启动。
//
// 空表=合法放行；三条校验仅对已存在的行生效：规范化 URL 合法、无规范化
// 重复、每个非空 tenant_id 对应存在组织。
func ValidateAssignments(assignments []AssignmentShape, knownTenants map[uint]bool) error {
	byEndpoint := map[string][]uint{}
	for _, assignment := range assignments {
		endpoint, err := NormalizeEndpointURL(assignment.EndpointURL)
		if err != nil {
			return fmt.Errorf("tenant %d endpoint %q: %w", assignment.TenantID, assignment.EndpointURL, err)
		}
		if assignment.TenantID != 0 && !knownTenants[assignment.TenantID] {
			return fmt.Errorf("tenant %d: %w", assignment.TenantID, ErrMissingTenant)
		}
		byEndpoint[endpoint] = append(byEndpoint[endpoint], assignment.TenantID)
	}
	endpoints := make([]string, 0, len(byEndpoint))
	for endpoint := range byEndpoint {
		endpoints = append(endpoints, endpoint)
	}
	sort.Strings(endpoints)
	for _, endpoint := range endpoints {
		if assigned := byEndpoint[endpoint]; len(assigned) >= 2 {
			sort.Slice(assigned, func(i, j int) bool { return assigned[i] < assigned[j] })
			return fmt.Errorf("endpoint %q assigned to tenants %v: %w", endpoint, assigned, ErrSharedEndpoint)
		}
	}
	return nil
}
