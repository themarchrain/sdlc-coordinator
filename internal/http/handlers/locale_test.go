package handlers

import (
	"net/http"
	"strings"
	"testing"

	"sdlc-coordinator/internal/i18n"
)

func TestRequestLocaleCapsCombinedHeaderBytes(t *testing.T) {
	oversizedLine := strings.Repeat("en,", 2048) + "en"
	header := http.Header{}
	header.Add("Accept-Language", oversizedLine)
	if got := requestLocale(header); got != i18n.ZhCN {
		t.Fatalf("single oversized line = %q, want %q", got, i18n.ZhCN)
	}

	header = http.Header{}
	for index := 0; index < 3; index++ {
		header.Add("Accept-Language", strings.Repeat("en,", 700)+"en")
	}
	if got := requestLocale(header); got != i18n.ZhCN {
		t.Fatalf("combined oversized lines = %q, want %q", got, i18n.ZhCN)
	}

	header = http.Header{}
	header.Add("Accept-Language", "en")
	if got := requestLocale(header); got != i18n.EN {
		t.Fatalf("small header = %q, want %q", got, i18n.EN)
	}
}
