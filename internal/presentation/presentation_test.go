package presentation

import (
	"local/ai-image-marker/internal/marker"
	"strings"
	"testing"
)

func TestInspectDoesNotInventMissingDescription(t *testing.T) {
	m := Inspect(map[string]any{marker.SourceTag: marker.SourceBase + marker.SourceTypes[0]})
	if m.Source != "Fully AI-generated" || m.Description != "Not present in this file" {
		t.Fatalf("%+v", m)
	}
}
func TestInspectReadsSavedDescription(t *testing.T) {
	for _, v := range []any{"AI-generated image", map[string]any{"x-default": "AI-generated image"}} {
		if got := Inspect(map[string]any{"XMP-dc:Description": v}).Description; got != "AI-generated image" {
			t.Fatal(got)
		}
	}
}
func TestInspectPreservesUnknownSource(t *testing.T) {
	m := Inspect(map[string]any{marker.SourceTag: "http://example.test/unknown", "IFD0:ImageDescription": "An existing caption", "JUMBF:JUMDLabel": "c2pa"})
	if m.Source != "http://example.test/unknown" || m.ExifDescription != "An existing caption" || !m.HasProvenance {
		t.Fatalf("%+v", m)
	}
}
func TestCountsSeparateQueuedAndFinished(t *testing.T) {
	c := Count([]marker.Result{{Status: "Queued"}, {Status: "Queued"}, {Status: "Added"}, {Status: "Skipped"}, {Status: "Error"}})
	if c.Ready != 2 || c.Added != 1 || c.Skipped != 1 || c.Errors != 1 {
		t.Fatalf("%+v", c)
	}
	if !strings.Contains(c.Summary(), "2 ready") {
		t.Fatal(c.Summary())
	}
}
func TestExistingCaptionKeptMessage(t *testing.T) {
	r := marker.Result{Status: "Added", Detail: "AI declaration added; existing description kept"}
	if !strings.Contains(Detail(r), "existing description kept") {
		t.Fatal(Detail(r))
	}
}
func TestOutputHintMatchesMode(t *testing.T) {
	s := marker.Defaults()
	if !strings.Contains(OutputHint(s), "Original files stay unchanged") {
		t.Fatal(OutputHint(s))
	}
	s.UpdateOriginals = true
	if !strings.Contains(OutputHint(s), "backup") {
		t.Fatal(OutputHint(s))
	}
}

func TestCurrentMarking(t *testing.T) {
	cases := []struct{ key, value, want string }{
		{marker.SourceTag, marker.SourceBase + marker.SourceTypes[0], "Fully AI-generated"},
		{marker.SourceTag, marker.SourceBase + marker.SourceTypes[1], "Contains AI-generated elements"},
		{marker.SourceTag, marker.SourceBase + "digitalCapture", "Other source type"},
		{"XMP-dc:Description", "Created using artificial intelligence", "AI disclosure present"},
		{"IFD0:Software", "ComfyUI", "Possible AI metadata"},
		{"JUMBF:JUMDLabel", "c2pa", "Content Credentials present"},
		{"SourceFile", "AI-generated.jpg", "No AI marking found"},
	}
	for _, c := range cases {
		if got := CurrentMarking(map[string]any{c.key: c.value}).Label; got != c.want {
			t.Errorf("%s: got %q, want %q", c.value, got, c.want)
		}
	}
}

func TestCredentialCreationAction(t *testing.T) {
	uri := marker.SourceBase + marker.SourceTypes[0]
	record := map[string]any{"action": "c2pa.created", "digitalSourceType": uri}
	for _, actions := range []any{record, []any{map[string]any{"action": "c2pa.opened"}, record}} {
		m := map[string]any{"CBOR:Copy1:Actions": actions, "JUMBF:JUMDLabel": "c2pa.claim.v2"}
		v := CurrentMarking(m)
		if v.Label != "Fully AI-generated" || v.Origin != "Declared in Content Credentials" || Inspect(m).SourceURI != uri || marker.SkipReason(m) == "" {
			t.Fatalf("creation record: %+v", v)
		}
		m["JUMBF:Copy2:JUMDLabel"] = "c2pa.claim.v2"
		if CurrentMarking(m).Tone == "labelled" {
			t.Fatal("ambiguous multi-manifest provenance marked as AI")
		}
	}
	m := map[string]any{"CBOR:Actions": map[string]any{"action": "c2pa.edited", "parameters": record}, "JUMBF:JUMDLabel": "c2pa"}
	if got := CurrentMarking(m); got.Tone == "labelled" {
		t.Fatalf("nested parameter treated as creation: %+v", got)
	}
}
