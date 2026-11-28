package configuration

import (
	"errors"
	"testing"
)

func slotFixture(format, model string) ConnectionSlot {
	return ConnectionSlot{BaseURL: "https://" + format + ".example", APIKey: format + "-key", Model: model}
}

func TestResolveCLIPriority(t *testing.T) {
	anthropicOnly := map[string]ConnectionSlot{APIFormatAnthropicMessages: slotFixture(APIFormatAnthropicMessages, "m-anthropic")}
	slot, format, err := ResolveCLIConnection("pi-cli", anthropicOnly)
	if err != nil || format != APIFormatAnthropicMessages || slot.Model != "m-anthropic" {
		t.Fatalf("only anthropic: pi must pick anthropic, got format=%s model=%s err=%v", format, slot.Model, err)
	}

	completionsAndAnthropic := map[string]ConnectionSlot{
		APIFormatOpenAICompletions: slotFixture(APIFormatOpenAICompletions, "m-completions"),
		APIFormatAnthropicMessages: slotFixture(APIFormatAnthropicMessages, "m-anthropic"),
	}
	slot, format, err = ResolveCLIConnection("pi-cli", completionsAndAnthropic)
	if err != nil || format != APIFormatOpenAICompletions || slot.Model != "m-completions" {
		t.Fatalf("completions+anthropic: pi must pick completions, got format=%s model=%s err=%v", format, slot.Model, err)
	}

	responsesAndAnthropic := map[string]ConnectionSlot{
		APIFormatOpenAIResponses:   slotFixture(APIFormatOpenAIResponses, "m-responses"),
		APIFormatAnthropicMessages: slotFixture(APIFormatAnthropicMessages, "m-anthropic"),
	}
	slot, format, err = ResolveCLIConnection("pi-cli", responsesAndAnthropic)
	if err != nil || format != APIFormatOpenAIResponses || slot.Model != "m-responses" {
		t.Fatalf("responses+anthropic: pi must pick responses, got format=%s model=%s err=%v", format, slot.Model, err)
	}

	all := map[string]ConnectionSlot{
		APIFormatAnthropicMessages: slotFixture(APIFormatAnthropicMessages, "m-anthropic"),
		APIFormatOpenAICompletions: slotFixture(APIFormatOpenAICompletions, "m-completions"),
		APIFormatOpenAIResponses:   slotFixture(APIFormatOpenAIResponses, "m-responses"),
	}
	slot, format, err = ResolveCLIConnection("pi-cli", all)
	if err != nil || format != APIFormatOpenAICompletions || slot.Model != "m-completions" {
		t.Fatalf("all slots: pi must pick completions, got format=%s model=%s err=%v", format, slot.Model, err)
	}
	slot, format, err = ResolveCLIConnection("codex-cli", all)
	if err != nil || format != APIFormatOpenAIResponses || slot.Model != "m-responses" {
		t.Fatalf("codex must pick responses, got format=%s model=%s err=%v", format, slot.Model, err)
	}
	slot, format, err = ResolveCLIConnection("claude-cli", all)
	if err != nil || format != APIFormatAnthropicMessages || slot.Model != "m-anthropic" {
		t.Fatalf("claude must pick anthropic, got format=%s model=%s err=%v", format, slot.Model, err)
	}
}

func TestResolveCLIUnsupported(t *testing.T) {
	onlyCompletions := map[string]ConnectionSlot{APIFormatOpenAICompletions: slotFixture(APIFormatOpenAICompletions, "m-completions")}
	for _, cli := range []string{"codex-cli", "claude-cli"} {
		if _, _, err := ResolveCLIConnection(cli, onlyCompletions); !errors.Is(err, ErrCLIUnsupported) {
			t.Fatalf("%s with only completions must be unsupported, got %v", cli, err)
		}
	}
	if _, _, err := ResolveCLIConnection("pi-cli", onlyCompletions); err != nil {
		t.Fatalf("pi-cli with only completions must resolve, got %v", err)
	}

	for _, cli := range []string{"codex-cli", "claude-cli", "pi-cli"} {
		if _, _, err := ResolveCLIConnection(cli, map[string]ConnectionSlot{}); !errors.Is(err, ErrCLIUnsupported) {
			t.Fatalf("%s with no slots must be unsupported, got %v", cli, err)
		}
	}

	partialResponses := map[string]ConnectionSlot{APIFormatOpenAIResponses: {BaseURL: "https://responses.example", APIKey: "responses-key"}}
	if _, _, err := ResolveCLIConnection("codex-cli", partialResponses); !errors.Is(err, ErrCLIUnsupported) {
		t.Fatalf("partial slot must not count as complete, got %v", err)
	}
}

func TestSupportedCLIsOrder(t *testing.T) {
	onlyResponses := map[string]ConnectionSlot{APIFormatOpenAIResponses: slotFixture(APIFormatOpenAIResponses, "m-responses")}
	got := SupportedCLIs(onlyResponses)
	if len(got) != 2 || got[0] != "codex-cli" || got[1] != "pi-cli" {
		t.Fatalf("supported clis = %#v, want [codex-cli pi-cli] in fixed order", got)
	}
	if !CLISupportedBySlots("pi-cli", onlyResponses) || CLISupportedBySlots("claude-cli", onlyResponses) {
		t.Fatal("CLISupportedBySlots disagrees with SupportedCLIs")
	}
}
