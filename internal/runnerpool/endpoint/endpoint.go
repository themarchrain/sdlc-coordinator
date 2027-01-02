package endpoint

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// ErrInvalidEndpointURL 报告 Runner 端点不是合法的绝对 http(s) URL。
var ErrInvalidEndpointURL = errors.New("runner endpoint url must be absolute http(s) with host")

func Normalize(raw string) (string, error) {
	endpoint := strings.TrimSpace(raw)
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidEndpointURL, err)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", ErrInvalidEndpointURL
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	port := parsed.Port()
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(host) == "" || strings.HasSuffix(host, ".") {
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
