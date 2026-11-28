package desktop

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"local/ai-image-marker/internal/marker"
	"local/ai-image-marker/internal/presentation"
)

type Preferences struct {
	Automatic bool   `json:"process_automatically"`
	View      string `json:"view"`
}
type Item struct {
	marker.Result
	Marking  *presentation.Marking `json:"marking,omitempty"`
	ID       int                   `json:"id"`
	Name     string                `json:"name"`
	Thumb    string                `json:"-"`
	HasThumb bool                  `json:"has_thumb"`
	Width    int                   `json:"width"`
	Height   int                   `json:"height"`
	Format   string                `json:"format"`
}
type State struct {
	Items       []Item          `json:"items"`
	Settings    marker.Settings `json:"settings"`
	Preferences Preferences     `json:"preferences"`
	Busy        bool            `json:"busy"`
	Loading     bool            `json:"loading"`
	Stopping    bool            `json:"stopping"`
	Done        int             `json:"done"`
	Total       int             `json:"total"`
	Message     string          `json:"message"`
	LogError    string          `json:"log_error"`
	Version     string          `json:"version"`
}
type History struct {
	File      string `json:"file"`
	Time      string `json:"time"`
	Count     int    `json:"count"`
	Added     int    `json:"added"`
	Skipped   int    `json:"skipped"`
	Errors    int    `json:"errors"`
	Cancelled int    `json:"cancelled"`
}
type Report struct {
	Version  string          `json:"version"`
	Settings marker.Settings `json:"settings"`
	Results  []marker.Result `json:"results"`
}
type Inspection struct {
	Path            string         `json:"path"`
	Source          string         `json:"source"`
	URI             string         `json:"uri"`
	Description     string         `json:"description"`
	ExifDescription string         `json:"exif_description"`
	Caption         string         `json:"caption"`
	HasProvenance   bool           `json:"has_provenance"`
	All             map[string]any `json:"all"`
}
type Controller struct {
	mu        sync.Mutex
	addMu     sync.Mutex
	state     State
	engine    marker.Engine
	root      string
	nextID    int
	cancel    context.CancelFunc
	stopEpoch int
	Notify    func()
}

func New(root string, engine marker.Engine) (*Controller, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	c := &Controller{root: root, engine: engine, state: State{Settings: marker.Defaults(), Preferences: Preferences{View: "grid"}, Version: marker.Version, Items: []Item{}, Message: "Add your images to get started."}}
	if b, err := os.ReadFile(filepath.Join(root, "settings.json")); err == nil {
		s := c.state.Settings
		if json.Unmarshal(b, &s) == nil && s.Validate() == nil {
			c.state.Settings = s
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "preferences.json")); err == nil {
		_ = json.Unmarshal(b, &c.state.Preferences)
	}
	if c.state.Preferences.View != "list" {
		c.state.Preferences.View = "grid"
	}
	return c, nil
}
func (c *Controller) Snapshot() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.state
	s.Items = append([]Item{}, s.Items...)
	return s
}
func (c *Controller) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state.Busy || c.state.Loading
}
func (c *Controller) signal() {
	if c.Notify != nil {
		c.Notify()
	}
}
func (c *Controller) Ready() int { c.mu.Lock(); defer c.mu.Unlock(); return c.readyLocked() }
func (c *Controller) readyLocked() int {
	n := 0
	for _, i := range c.state.Items {
		if i.Status == "Queued" {
			n++
		}
	}
	return n
}
func (c *Controller) SetEngine(engine marker.Engine) { c.mu.Lock(); c.engine = engine; c.mu.Unlock() }

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
func (c *Controller) SaveSettings(s marker.Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Busy {
		return errors.New("wait for the batch to finish before changing its settings")
	}
	if err := writeJSON(filepath.Join(c.root, "settings.json"), s); err != nil {
		return err
	}
	c.state.Settings = s
	c.state.Message = "Declaration settings saved for the next batch."
	return nil
}
func (c *Controller) SavePreferences(p Preferences) error {
	if p.View != "grid" && p.View != "list" {
		return errors.New("unknown image view")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := writeJSON(filepath.Join(c.root, "preferences.json"), p); err != nil {
		return err
	}
	c.state.Preferences = p
	return nil
}

// Add serialises thumbnail decoding, but it does not block the active label batch.
func (c *Controller) Add(paths []string) {
	c.addMu.Lock()
	defer c.addMu.Unlock()
	c.mu.Lock()
	engine := c.engine
	epoch := c.stopEpoch
	c.state.Loading = true
	c.state.Message = "Reading images and preparing thumbnails…"
	c.mu.Unlock()
	c.signal()
	var rejected []marker.Result
	for _, path := range paths {
		c.mu.Lock()
		stopped := c.stopEpoch != epoch
		c.mu.Unlock()
		if stopped {
			break
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			continue
		}
		c.mu.Lock()
		duplicate := false
		for _, i := range c.state.Items {
			same := i.Input == abs || (runtime.GOOS == "windows" && strings.EqualFold(i.Input, abs))
			if same && (i.Status == "Queued" || i.Status == "Checking") {
				duplicate = true
				break
			}
		}
		c.mu.Unlock()
		if duplicate {
			continue
		}
		i := Item{Result: marker.Result{Input: abs, Status: "Queued", Detail: "Ready to apply the current declaration"}, Name: filepath.Base(abs)}
		info, err := os.Lstat(abs)
		if err != nil {
			i.Status = "Error"
			i.Detail = err.Error()
		} else if !info.Mode().IsRegular() {
			i.Status = "Skipped"
			i.Detail = "Folders and symbolic links are not processed. Add individual image files."
		} else {
			ext := strings.ToLower(filepath.Ext(abs))
			i.Format = strings.ToUpper(strings.TrimPrefix(ext, "."))
			if i.Format == "JPG" {
				i.Format = "JPEG"
			}
			switch ext {
			case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".webp":
				i.Thumb, i.Width, i.Height = thumbnail(abs)
				if engine.Executable != "" {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					metadata, err := engine.ReadMetadata(ctx, abs)
					cancel()
					if err != nil {
						i.Status = "Error"
						i.Detail = err.Error()
					} else {
						marking := presentation.CurrentMarking(metadata)
						i.Marking = &marking
						if reason := marker.SkipReason(metadata); reason != "" {
							i.Status = "Skipped"
							i.Detail = reason
						}
					}
				}
			default:
				i.Status = "Skipped"
				i.Detail = "Unsupported format. Use JPEG, PNG, TIFF or WebP."
			}
		}
		i.HasThumb = i.Thumb != ""
		if i.Status != "Queued" {
			i.Time = time.Now().UTC().Format(time.RFC3339)
			rejected = append(rejected, i.Result)
		}
		c.mu.Lock()
		c.nextID++
		i.ID = c.nextID
		c.state.Items = append(c.state.Items, i)
		c.mu.Unlock()
		c.signal()
	}
	c.mu.Lock()
	settings := c.state.Settings
	c.mu.Unlock()
	if len(rejected) > 0 {
		c.log(settings, rejected)
	}
	c.mu.Lock()
	c.state.Loading = false
	if !c.state.Busy {
		c.state.Stopping = false
	}
	ready := c.readyLocked()
	auto := c.state.Preferences.Automatic && !c.state.Busy && epoch == c.stopEpoch
	if epoch != c.stopEpoch {
		c.state.Message = "Import stopped. Images already in the queue are kept."
	} else if c.state.Busy {
		c.state.Message = "The current batch continues. Any new images are queued for the next batch."
	} else if ready > 0 {
		c.state.Message = "Ready when you are. Check the declaration, then label your images."
	} else {
		c.state.Message = "Select an image to see why it was skipped or needs attention."
	}
	c.mu.Unlock()
	c.signal()
	if auto && ready > 0 {
		_ = c.Start()
	}
}

func (c *Controller) Remove(id int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Busy || c.state.Loading {
		return errors.New("finish or stop the current work before removing images")
	}
	if id == 0 {
		c.state.Items = []Item{}
	} else {
		found := false
		for n, i := range c.state.Items {
			if i.ID == id {
				c.state.Items = append(c.state.Items[:n], c.state.Items[n+1:]...)
				found = true
				break
			}
		}
		if !found {
			return errors.New("image not found")
		}
	}
	c.state.Message = "Queue updated. No image files were deleted."
	return nil
}
func (c *Controller) Item(id int) (Item, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, i := range c.state.Items {
		if i.ID == id {
			return i, nil
		}
	}
	return Item{}, errors.New("select an image first")
}
func (c *Controller) Path(id int) (string, error) {
	i, err := c.Item(id)
	if err != nil {
		return "", err
	}
	if i.Output != "" {
		return i.Output, nil
	}
	return i.Input, nil
}

func (c *Controller) Start() error {
	c.mu.Lock()
	if c.state.Busy || c.state.Loading {
		c.mu.Unlock()
		return errors.New("wait for the current task to finish")
	}
	if c.engine.Executable == "" {
		c.mu.Unlock()
		return errors.New("ExifTool is still preparing")
	}
	var jobs []Item
	for _, i := range c.state.Items {
		if i.Status == "Queued" {
			jobs = append(jobs, i)
		}
	}
	if len(jobs) == 0 {
		c.mu.Unlock()
		return errors.New("add images to the queue first")
	}
	s := c.state.Settings
	engine := c.engine
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.state.Busy = true
	c.state.Stopping = false
	c.state.Done = 0
	c.state.Total = len(jobs)
	c.state.LogError = ""
	c.state.Message = "Checking existing metadata…"
	c.mu.Unlock()
	c.signal()
	go func() {
		defer cancel()
		var results []marker.Result
		for n, job := range jobs {
			if ctx.Err() == nil {
				c.update(job.ID, marker.Result{Input: job.Input, Status: "Checking", Detail: "Checking existing metadata and verifying the saved image"})
				c.mu.Lock()
				c.state.Message = fmt.Sprintf("Labelling %d of %d · %s", n+1, len(jobs), job.Name)
				c.mu.Unlock()
				c.signal()
			}
			var r marker.Result
			if ctx.Err() != nil {
				r = marker.Result{Input: job.Input, Time: time.Now().UTC().Format(time.RFC3339), Status: "Cancelled", Detail: "Not processed"}
			} else {
				fc, stop := context.WithTimeout(ctx, 3*time.Minute)
				r = engine.Process(fc, job.Input, s)
				stop()
				if ctx.Err() != nil && r.Status == "Error" {
					r.Status = "Cancelled"
				}
			}
			results = append(results, r)
			c.update(job.ID, r)
			c.mu.Lock()
			c.state.Done = n + 1
			c.mu.Unlock()
			c.signal()
		}
		c.log(s, results)
		counts := presentation.Count(results)
		cancelled := ctx.Err() != nil
		c.mu.Lock()
		c.cancel = nil
		c.state.Busy = false
		c.state.Stopping = false
		c.state.Message = "Batch finished · " + counts.Summary() + "."
		if cancelled {
			c.state.Message = "Batch stopped. Completed outputs have been kept."
		}
		auto := !cancelled && !c.state.Loading && c.state.Preferences.Automatic && c.readyLocked() > 0
		c.mu.Unlock()
		c.signal()
		if auto {
			_ = c.Start()
		}
	}()
	return nil
}
func (c *Controller) update(id int, r marker.Result) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for n := range c.state.Items {
		if c.state.Items[n].ID == id {
			c.state.Items[n].Result = r
			return
		}
	}
}
func (c *Controller) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopEpoch++
	if c.state.Loading {
		c.state.Stopping = true
		c.state.Message = "Stopping image import after the current thumbnail…"
	}
	if c.cancel != nil {
		c.state.Stopping = true
		c.state.Message = "Stopping safely. Completed files will be kept."
		c.cancel()
	}
}

func (c *Controller) Inspect(id int) (Inspection, error) {
	c.mu.Lock()
	busy := c.state.Busy
	engine := c.engine
	c.mu.Unlock()
	if busy {
		return Inspection{}, errors.New("wait for the batch to finish before inspecting metadata")
	}
	path, err := c.Path(id)
	if err != nil {
		return Inspection{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return Inspection{}, err
	}
	if !info.Mode().IsRegular() {
		return Inspection{}, errors.New("metadata viewing requires an individual image file, not a folder or symbolic link")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	m, err := engine.Read(ctx, path)
	if err != nil {
		return Inspection{}, err
	}
	v := presentation.Inspect(m)
	return Inspection{Path: path, Source: v.Source, URI: v.SourceURI, Description: v.Description, ExifDescription: v.ExifDescription, Caption: v.Caption, HasProvenance: v.HasProvenance, All: m}, nil
}

func (c *Controller) log(s marker.Settings, results []marker.Result) {
	dir := filepath.Join(c.root, "reports")
	err := os.MkdirAll(dir, 0700)
	if err == nil {
		var f *os.File
		f, err = os.CreateTemp(dir, "batch-"+time.Now().Format("20060102-150405")+"-*.json")
		if err == nil {
			e := json.NewEncoder(f)
			e.SetIndent("", "  ")
			err = e.Encode(Report{marker.Version, s, results})
			ce := f.Close()
			if err == nil {
				err = ce
			}
		}
	}
	if err != nil {
		c.mu.Lock()
		c.state.LogError = "Automatic log could not be saved: " + err.Error() + ". Export a CSV report instead."
		c.mu.Unlock()
	}
}
func (c *Controller) LogsDir() (string, error) {
	dir := filepath.Join(c.root, "reports")
	return dir, os.MkdirAll(dir, 0700)
}
func (c *Controller) History() ([]History, error) {
	dir, err := c.LogsDir()
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var h []History
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		r, err := c.ReadReport(f.Name())
		if err != nil {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		counts := presentation.Count(r.Results)
		h = append(h, History{f.Name(), info.ModTime().Format(time.RFC3339), len(r.Results), counts.Added, counts.Skipped, counts.Errors, counts.Cancelled})
	}
	sort.Slice(h, func(i, j int) bool { return h[i].File > h[j].File })
	if len(h) > 200 {
		h = h[:200]
	}
	return h, nil
}
func (c *Controller) ReadReport(name string) (Report, error) {
	if name != filepath.Base(name) || strings.ContainsAny(name, "/\\") || !strings.HasSuffix(name, ".json") {
		return Report{}, errors.New("invalid report name")
	}
	path := filepath.Join(c.root, "reports", name)
	info, err := os.Stat(path)
	if err != nil {
		return Report{}, err
	}
	if info.Size() > 16<<20 {
		return Report{}, errors.New("report is too large to preview; open saved logs instead")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Report{}, err
	}
	var r Report
	err = json.Unmarshal(b, &r)
	return r, err
}
func (c *Controller) ExportCSV(path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".csv") {
		return errors.New("use a .csv filename")
	}
	s := c.Snapshot()
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte{0xef, 0xbb, 0xbf})
	w := csv.NewWriter(f)
	w.UseCRLF = true
	if err == nil {
		err = w.Write([]string{"Time (UTC)", "Input", "Status", "Details", "Output", "Backup", "Before SHA256", "After SHA256"})
	}
	for _, i := range s.Items {
		if err != nil {
			break
		}
		r := i.Result
		v := []string{r.Time, r.Input, presentation.Status(r.Status), r.Detail, r.Output, r.Backup, r.BeforeSHA256, r.AfterSHA256}
		for n := range v {
			t := strings.TrimLeft(v[n], " \t\r\n")
			if t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
				v[n] = "'" + v[n]
			}
		}
		err = w.Write(v)
	}
	w.Flush()
	if err == nil {
		err = w.Error()
	}
	ce := f.Close()
	if err == nil {
		err = ce
	}
	return err
}

func (c *Controller) CurrentMarking(id int) (presentation.Marking, error) {
	path, err := c.Path(id)
	if err != nil {
		return presentation.Marking{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return presentation.Marking{}, err
	}
	if !info.Mode().IsRegular() {
		return presentation.Marking{}, errors.New("select a supported image file")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".webp":
	default:
		return presentation.Marking{}, errors.New("select a supported image file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	metadata, err := c.engine.ReadMetadata(ctx, path)
	if err != nil {
		return presentation.Marking{}, err
	}
	return presentation.CurrentMarking(metadata), nil
}
