package i18n

import (
	"context"
	"testing"
)

func TestResolveAcceptLanguage(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   Locale
	}{
		{name: "missing", header: "", want: ZhCN},
		{name: "blank", header: "   ", want: ZhCN},
		{name: "unregistered only", header: "fr", want: ZhCN},
		{name: "zh base", header: "zh", want: ZhCN},
		{name: "zh-CN", header: "zh-CN", want: ZhCN},
		{name: "zh-TW", header: "zh-TW", want: ZhCN},
		{name: "en base", header: "en", want: EN},
		{name: "en-US", header: "en-US", want: EN},
		{name: "EN-gb", header: "EN-gb", want: EN},
		{name: "skip unregistered by weight", header: "fr, en-GB;q=0.8, zh;q=0.2", want: EN},
		{name: "higher weight wins", header: "en;q=0.2, zh;q=0.9", want: ZhCN},
		{name: "equal weight keeps request order", header: "en;q=0.5, zh;q=0.5", want: EN},
		{name: "zero weight skipped", header: "en;q=0, zh;q=0.5", want: ZhCN},
		{name: "wildcard does not beat explicit", header: "*, en;q=0.5", want: EN},
		{name: "wildcard alone falls back", header: "*", want: ZhCN},
		{name: "invalid weight falls back", header: "en;q=bad", want: ZhCN},
		{name: "out of range weight falls back", header: "en;q=2", want: ZhCN},
		{name: "undetermined falls back", header: "und", want: ZhCN},
		{name: "undetermined region falls back", header: "und-US", want: ZhCN},
		{name: "skip only the invalid weight", header: "zh;q=2, en;q=0.5", want: EN},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := Resolve(testCase.header); got != testCase.want {
				t.Fatalf("Resolve(%q) = %q, want %q", testCase.header, got, testCase.want)
			}
		})
	}
}

func TestLocaleContextRoundTrip(t *testing.T) {
	if got := FromContext(WithLocale(context.Background(), EN)); got != EN {
		t.Fatalf("context locale = %q, want %q", got, EN)
	}
	if got := FromContext(context.Background()); got != ZhCN {
		t.Fatalf("missing context locale = %q, want %q", got, ZhCN)
	}
}
