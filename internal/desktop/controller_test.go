package desktop

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"local/ai-image-marker/internal/marker"
)

func imageFile(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	im := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			im.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 8), 100, 255})
		}
	}
	if err = png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}
func newController(t *testing.T) *Controller {
	t.Helper()
	c, err := New(t.TempDir(), marker.Engine{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func integrationController(t *testing.T) *Controller {
	t.Helper()
	tool := os.Getenv("AI_MARKER_TEST_EXIFTOOL")
	if tool == "" {
		t.Skip("set AI_MARKER_TEST_EXIFTOOL")
	}
	c := newController(t)
	c.SetEngine(marker.Engine{Executable: "perl", Prefix: []string{tool}})
	return c
}
func waitDone(t *testing.T, c *Controller) {
	t.Helper()
	end := time.Now().Add(15 * time.Second)
	for time.Now().Before(end) {
		if !c.Busy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("batch did not finish")
}

func TestAddThumbnailsAndDuplicateQueue(t *testing.T) {
	c := newController(t)
	p := imageFile(t, "image £ 测试.png")
	c.Add([]string{p, p})
	s := c.Snapshot()
	if len(s.Items) != 1 || s.Items[0].Status != "Queued" || s.Items[0].Width != 40 || s.Items[0].Height != 30 || !s.Items[0].HasThumb {
		t.Fatalf("%+v", s.Items)
	}
	if !strings.HasPrefix(s.Items[0].Thumb, "data:image/jpeg;base64,") {
		t.Fatal("thumbnail missing")
	}
	b, _ := json.Marshal(s)
	if bytes.Contains(b, []byte("base64,")) {
		t.Fatal("state broadcasts should not repeat thumbnail data")
	}
	if err := c.Remove(s.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("remove deleted image", err)
	}
}
func TestSettingsAndPreferencesMigrate(t *testing.T) {
	c := newController(t)
	s := marker.Defaults()
	s.AddDescription = false
	s.UpdateOriginals = true
	if err := c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err := c.SavePreferences(Preferences{Automatic: true, View: "list"}); err != nil {
		t.Fatal(err)
	}
	other, err := New(c.root, marker.Engine{})
	if err != nil {
		t.Fatal(err)
	}
	snap := other.Snapshot()
	if snap.Settings != s || !snap.Preferences.Automatic || snap.Preferences.View != "list" {
		t.Fatalf("%+v", snap)
	}
	s.SourceType = "invalid"
	if c.SaveSettings(s) == nil {
		t.Fatal("accepted invalid source")
	}
}

func TestStopImportKeepsFilesUntouched(t *testing.T) {
	c := newController(t)
	p := imageFile(t, "import.png")
	before, _ := os.ReadFile(p)
	c.Notify = func() {
		if c.Snapshot().Loading {
			c.Stop()
		}
	}
	c.Add([]string{p})
	if c.Busy() || len(c.Snapshot().Items) != 0 {
		t.Fatal("import was not stopped")
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("stopped import changed source")
	}
}
func TestUnsupportedInputsAreLogged(t *testing.T) {
	c := newController(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "document.txt")
	os.WriteFile(p, []byte("keep me"), 0600)
	c.Add([]string{dir, p})
	s := c.Snapshot()
	if len(s.Items) != 2 || s.Items[0].Status != "Skipped" || s.Items[1].Status != "Skipped" {
		t.Fatalf("%+v", s.Items)
	}
	h, err := c.History()
	if err != nil || len(h) != 1 || h[0].Skipped != 2 {
		t.Fatalf("%+v %v", h, err)
	}
	if _, err = c.ReadReport("../settings.json"); err == nil {
		t.Fatal("accepted report traversal")
	}
	if _, err = c.Inspect(s.Items[0].ID); err == nil || !strings.Contains(err.Error(), "individual image file") {
		t.Fatalf("folder inspection was not rejected: %v", err)
	}
}
func TestCSVIncludesResultsAndEscapesFormulaText(t *testing.T) {
	c := newController(t)
	c.state.Items = []Item{{Result: marker.Result{Input: "C:\\image.png", Status: "Error", Detail: "=SUM(1,2)"}}}
	p := filepath.Join(t.TempDir(), "report.csv")
	if err := c.ExportCSV(p); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1][3] != "'=SUM(1,2)" {
		t.Fatalf("%q", rows)
	}
}
func TestIntegrationQueuedNextBatchAndInspector(t *testing.T) {
	c := integrationController(t)
	p1 := imageFile(t, "first.png")
	p2 := imageFile(t, "second.png")
	original, _ := os.ReadFile(p1)
	c.Add([]string{p1})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if c.SaveSettings(marker.Defaults()) == nil {
		t.Fatal("settings changed during batch")
	}
	if c.Remove(0) == nil {
		t.Fatal("queue cleared during batch")
	}
	c.Add([]string{p2})
	waitDone(t, c)
	s := c.Snapshot()
	if len(s.Items) != 2 || s.Items[0].Status != "Added" || s.Items[1].Status != "Queued" {
		t.Fatalf("%+v", s.Items)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	waitDone(t, c)
	inspection, err := c.Inspect(s.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.URI != marker.SourceBase+marker.SourceTypes[0] || inspection.Description != marker.Defaults().Disclaimer {
		t.Fatalf("%+v", inspection)
	}
	after, _ := os.ReadFile(p1)
	if !bytes.Equal(original, after) {
		t.Fatal("original image changed")
	}
	h, err := c.History()
	if err != nil || len(h) != 2 {
		t.Fatalf("history: %+v, %v", h, err)
	}
}
func TestIntegrationStopLeavesInputsAndReports(t *testing.T) {
	c := integrationController(t)
	p := imageFile(t, "stop.png")
	before, _ := os.ReadFile(p)
	c.Add([]string{p})
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	c.Stop()
	waitDone(t, c)
	s := c.Snapshot()
	if s.Items[0].Status != "Cancelled" {
		t.Fatalf("%+v", s.Items[0])
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Fatal("cancelled image changed")
	}
	h, err := c.History()
	if err != nil || len(h) != 1 || h[0].Cancelled != 1 {
		t.Fatalf("%+v %v", h, err)
	}
}
func TestIntegrationAutomaticProcessing(t *testing.T) {
	c := integrationController(t)
	if err := c.SavePreferences(Preferences{Automatic: true, View: "grid"}); err != nil {
		t.Fatal(err)
	}
	c.Add([]string{imageFile(t, "auto.png")})
	waitDone(t, c)
	if c.Snapshot().Items[0].Status != "Added" {
		t.Fatal(c.Snapshot().Items[0].Status)
	}
}

func TestSelectedImageMarkingReadsInputAndOutput(t *testing.T) {
	c := integrationController(t)
	p := imageFile(t, "AI-generated.png")
	c.Add([]string{p})
	id := c.Snapshot().Items[0].ID
	check := func(want string) {
		t.Helper()
		v, err := c.CurrentMarking(id)
		if err != nil || v.Label != want {
			t.Fatalf("marking = %+v, error = %v; want %s", v, err, want)
		}
	}
	check("No AI marking found")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for c.Busy() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	item, err := c.Item(id)
	if err != nil || item.Output == "" || item.Output == p {
		t.Fatalf("expected labelled copy: %+v, %v", item, err)
	}
	check("Fully AI-generated")
	if err = os.Remove(item.Output); err != nil {
		t.Fatal(err)
	}
	if _, err = c.CurrentMarking(id); err == nil {
		t.Fatal("missing file reported as readable")
	}
}

func TestExistingCredentialExcludedOnImport(t *testing.T) {
	c := integrationController(t)
	f := os.Getenv("AI_MARKER_TEST_AI_CREDENTIAL")
	if f == "" {
		t.Skip("set AI_MARKER_TEST_AI_CREDENTIAL to a JPEG declaring AI creation in Content Credentials")
	}
	before, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "credential.jpg")
	if err = os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	s := marker.Defaults()
	s.UpdateOriginals = true
	if err = c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	if err = c.SavePreferences(Preferences{Automatic: true, View: "grid"}); err != nil {
		t.Fatal(err)
	}
	c.Add([]string{path})
	item := c.Snapshot().Items[0]
	if item.Status != "Skipped" || item.Marking == nil || item.Marking.Label != "Fully AI-generated" || item.Marking.Origin != "Declared in Content Credentials" || c.Ready() != 0 || c.Start() == nil {
		t.Fatalf("unexpected queue item: %+v", item)
	}
	v, err := c.CurrentMarking(item.ID)
	if err != nil || v != *item.Marking {
		t.Fatalf("sidebar mismatch: %+v, %v", v, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing image changed")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("unexpected output or backup")
	}
}
