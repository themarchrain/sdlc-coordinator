package endpoint

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

var (
	ErrInvalidEndpointURL = errors.New("runner endpoint url must be absolute http(s) with host")
	ErrSharedEndpoint     = errors.New("runner endpoint assigned to multiple tenants")
)

type AssignmentShape struct {
	TenantID    uint
	EndpointURL string
}

func Normalize(raw string) (string, error) {
	endpoint := strings.TrimSpace(raw)
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidEndpointURL, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	port := parsed.Port()
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(host) == "" {
		return "", ErrInvalidEndpointURL
	}
	if port != "" {
		portNum, err := strconv.ParseUint(port, 10, 16)
		if err != nil || portNum == 0 {
			return "", ErrInvalidEndpointURL
		}
		if (scheme == "http" && portNum == 80) || (scheme == "https" && portNum == 443) {
			port = ""
		} else {
			port = strconv.FormatUint(portNum, 10)
		}
	}
	switch {
	case port != "":
		parsed.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		parsed.Host = "[" + host + "]"
	default:
		parsed.Host = host
	}
	parsed.Scheme = scheme
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = ""
	return parsed.String(), nil
}

func DefaultEndpointConflict(assignments []AssignmentShape, knownTenants map[uint]bool, defaultEndpoint string) error {
	if strings.TrimSpace(defaultEndpoint) == "" {
		return nil
	}
	normalizedDefault, err := Normalize(defaultEndpoint)
	if err != nil {
		return fmt.Errorf("default runner endpoint %q: %w", defaultEndpoint, err)
	}
	holders := map[uint]bool{}
	assignedTenants := map[uint]bool{}
	for _, assignment := range assignments {
		normalized, err := Normalize(assignment.EndpointURL)
		if err != nil {
			return fmt.Errorf("tenant %d endpoint %q: %w", assignment.TenantID, assignment.EndpointURL, err)
		}
		assignedTenants[assignment.TenantID] = true
		if normalized == normalizedDefault {
			holders[assignment.TenantID] = true
		}
	}
	if len(holders) == 0 {
		return nil
	}
	holderIDs := make([]uint, 0, len(holders))
	for id := range holders {
		holderIDs = append(holderIDs, id)
	}
	sort.Slice(holderIDs, func(i, j int) bool { return holderIDs[i] < holderIDs[j] })
	emptyTenantIDs := make([]uint, 0, len(knownTenants))
	for id, known := range knownTenants {
		if known && !assignedTenants[id] {
			emptyTenantIDs = append(emptyTenantIDs, id)
		}
	}
	sort.Slice(emptyTenantIDs, func(i, j int) bool { return emptyTenantIDs[i] < emptyTenantIDs[j] })
	for _, holderID := range holderIDs {
		for _, emptyID := range emptyTenantIDs {
			if emptyID == holderID {
				continue
			}
			return fmt.Errorf("default runner endpoint %q is explicitly assigned to tenant %d while tenant %d has no runner assignments: %w",
				normalizedDefault, holderID, emptyID, ErrSharedEndpoint)
		}
	}
	return nil
}
