// Package marker adds AI provenance without replacing existing metadata.
package marker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
)

const Version = "2.3.0"
const SourceTag = "XMP-iptcExt:DigitalSourceType"
const SourceBase = "http://cv.iptc.org/newscodes/digitalsourcetype/"

var SourceTypes = []string{"trainedAlgorithmicMedia", "compositedWithTrainedAlgorithmicMedia", "compositeSynthetic"}

type Settings struct {
	SourceType      string `json:"source_type"`
	Disclaimer      string `json:"disclaimer"`
	AddDescription  bool   `json:"add_description"`
	UpdateOriginals bool   `json:"update_originals"`
}

func Defaults() Settings {
	return Settings{SourceType: SourceTypes[0], Disclaimer: "This image was created using artificial intelligence (AI).", AddDescription: true}
}

func (s Settings) Validate() error {
	ok := false
	for _, v := range SourceTypes {
		if s.SourceType == v {
			ok = true
		}
	}
	if !ok {
		return errors.New("choose one of the supported IPTC Digital Source Types")
	}
	if strings.ContainsRune(s.Disclaimer, 0) || len(s.Disclaimer) > 8000 {
		return errors.New("disclaimer must be under 8,000 UTF-8 bytes and contain no NUL characters")
	}
	if s.AddDescription && strings.TrimSpace(s.Disclaimer) == "" {
		return errors.New("enter a disclaimer or turn off the optional description")
	}
	return nil
}

type Result struct {
	Time         string `json:"time"`
	Input        string `json:"input"`
	Output       string `json:"output,omitempty"`
	Backup       string `json:"backup,omitempty"`
	Status       string `json:"status"`
	Detail       string `json:"detail"`
	BeforeSHA256 string `json:"before_sha256,omitempty"`
	AfterSHA256  string `json:"after_sha256,omitempty"`
}

type Engine struct {
	Executable     string
	Prefix         []string // Allows the same core to be tested with the official Perl distribution.
	PrepareCommand func(*exec.Cmd)
}

func (e Engine) run(ctx context.Context, args ...string) ([]byte, error) {
	// Disable auto-loaded ExifTool configuration: configuration files are executable Perl.
	base := append(append([]string{}, e.Prefix...), "-config", "", "-charset", "filename=UTF8", "-charset", "exiftool=UTF8", "-lang", "en")
	cmd := exec.CommandContext(ctx, e.Executable, append(base, args...)...)
	if e.PrepareCommand != nil {
		e.PrepareCommand(cmd)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ExifTool: %s: %w", strings.TrimSpace(stderr.String()), err)
	}
	// Do not silently proceed after a warning about a damaged or unusual file.
	if strings.TrimSpace(stderr.String()) != "" {
		return nil, fmt.Errorf("ExifTool reported: %s", strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (e Engine) Read(ctx context.Context, path string) (map[string]any, error) {
	return e.read(ctx, path, true)
}

// ReadMetadata omits the image-data hash used for write verification.
func (e Engine) ReadMetadata(ctx context.Context, path string) (map[string]any, error) {
	return e.read(ctx, path, false)
}

func (e Engine) read(ctx context.Context, path string, hash bool) (map[string]any, error) {
	args := []string{"-json", "-G1:4", "-a", "-s", "-n", "-struct", "-all"}
	if hash {
		args = append(args, "-ImageDataHash", "-api", "ImageHashType=SHA256")
	}
	b, err := e.run(ctx, append(args, "--", path)...)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err = d.Decode(&rows); err != nil || len(rows) != 1 {
		return nil, errors.New("could not read image metadata")
	}
	for k, v := range rows[0] {
		t := leaf(k)
		if t == "Error" || t == "Warning" {
			return nil, fmt.Errorf("image inspection reported %s: %v", t, v)
		}
	}
	return rows[0], nil
}

func leaf(k string) string   { p := strings.Split(k, ":"); return p[len(p)-1] }
func textValue(v any) string { b, _ := json.Marshal(v); return string(b) }

var aiDisclaimer = regexp.MustCompile(`(?i)(trainedalgorithmic|compositedwithtrained|compositesynthetic|algorithmicallyenhanced|generative[ _-]*ai|artificial[ _-]*intelligence|\bai[ _-]*(generated|created|produced|edited|enhanced|assisted|manipulated|image|art|content|composite|render)\b|\b(generated|created|produced|edited|enhanced|assisted|manipulated)[ _-]*(by|with|using)[ _-]*(an?[ _-]*)?ai\b|\bsynthetically[ _-]*(generated|created)\b|\bsynthetic[ _-]*(image|media)\b|\bmade[ _-]*with[ _-]*ai\b)`)
var generator = regexp.MustCompile(`(?i)(leonardo([ ._-]*ai)?|midjourney|stable[ _-]*diffusion|dall[ ._-]*e|comfyui|automatic1111|invokeai|adobe[ _-]*firefly|\bflux[ ._-]*[12]?\b|\bideogram\b)`)

// SkipReason deliberately errs on the side of leaving existing files untouched.
// This is declaration detection, not a classifier of an image's pixels.
func SkipReason(m map[string]any) string {
	for k, v := range m {
		lk := strings.ToLower(k)
		if strings.HasPrefix(k, "CBOR:") && leaf(k) == "Actions" {
			return "Existing Content Credentials action record; preserved"
		}
		if strings.Contains(lk, "jumbf") || strings.Contains(lk, "c2pa") || strings.Contains(lk, "contentcredentials") {
			return "Existing Content Credentials/provenance; skipped to avoid invalidating a signature"
		}
		if leaf(k) == "DigitalSourceType" && strings.TrimSpace(fmt.Sprint(v)) != "" {
			return "Digital Source Type already exists; existing declaration preserved"
		}
	}
	for k, v := range m {
		if k == "SourceFile" || strings.HasPrefix(k, "System:") || strings.HasPrefix(k, "File:") || strings.HasPrefix(k, "Composite:") || strings.HasPrefix(k, "ExifTool:") {
			continue
		}
		val := textValue(v)
		if aiDisclaimer.MatchString(val) {
			return "Existing AI wording in " + k
		}
		lk := strings.ToLower(k)
		if (strings.Contains(lk, "aisystem") || strings.Contains(lk, "aiprompt") || strings.Contains(lk, "prompt") || strings.Contains(lk, "parameters") || strings.Contains(lk, "workflow")) && strings.TrimSpace(val) != `""` {
			return "Possible AI generation metadata in " + k + "; preserved for review"
		}
		if generator.MatchString(val) {
			return "Possible existing AI provenance in " + k + "; preserved for review"
		}
	}
	return ""
}

func hasDescription(m map[string]any) bool {
	for k, v := range m {
		switch leaf(k) {
		case "Description", "ImageDescription", "Caption-Abstract":
			if v != nil {
				return true
			}
		}
	}
	return false
}

// Internal offsets may change when a metadata block grows. Their target data may not.
func structural(k string) bool {
	t := leaf(k)
	return t == "ExifOffset" || t == "GPSInfo" || t == "InteropOffset" || t == "MakerNoteOffset" || t == "ThumbnailOffset" || t == "StripOffsets" || t == "TileOffsets" || t == "PreviewImageStart" || t == "PreviewImageOffset" || t == "JpgFromRawStart" || t == "OtherImageStart" || t == "Padding" || t == "CurrentIPTCDigest" || t == "IPTCDigest"
}

func Verify(before, after map[string]any, added map[string]string) error {
	for k, v := range before {
		if k == "SourceFile" || strings.HasPrefix(k, "System:") || strings.HasPrefix(k, "File:") || strings.HasPrefix(k, "ExifTool:") || strings.HasPrefix(k, "Composite:") || structural(k) {
			continue
		}
		if a, ok := after[k]; !ok || !reflect.DeepEqual(v, a) {
			return fmt.Errorf("existing metadata would change (%s); result rejected", k)
		}
	}
	for k, v := range added {
		found := false
		for ak, av := range after {
			if leaf(ak) != leaf(k) {
				continue
			}
			if fmt.Sprint(av) == v {
				found = true
			}
			if lang, ok := av.(map[string]any); ok && lang["x-default"] == v {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("new metadata could not be verified (%s)", k)
		}
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyExclusive(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}

func uniqueCopy(src, base, ext string, mode os.FileMode) (string, error) {
	for n := 0; n < 10000; n++ {
		suffix := ""
		if n > 0 {
			suffix = fmt.Sprintf("-%d", n+1)
		}
		p := base + suffix + ext
		err := copyExclusive(src, p, mode)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return p, err
	}
	return "", errors.New("too many existing output files")
}

func (e Engine) Process(ctx context.Context, path string, s Settings) (r Result) {
	r = Result{Time: time.Now().UTC().Format(time.RFC3339), Input: path, Status: "Error"}
	fail := func(err error) Result { r.Detail = err.Error(); return r }
	if err := s.Validate(); err != nil {
		return fail(err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fail(err)
	}
	path = abs
	r.Input = abs
	info, err := os.Lstat(path)
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() {
		r.Status = "Skipped"
		r.Detail = "Not a regular image file (folders and symbolic links are not processed)"
		return
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".tif", ".tiff", ".webp":
	default:
		r.Status = "Skipped"
		r.Detail = "Supported formats: JPEG, PNG, TIFF and WebP"
		return
	}
	r.BeforeSHA256, err = hashFile(path)
	if err != nil {
		return fail(err)
	}
	before, err := e.Read(ctx, path)
	if err != nil {
		return fail(err)
	}
	if why := SkipReason(before); why != "" {
		r.Status = "Skipped"
		r.Detail = why
		return
	}
	var fileType string
	for k, v := range before {
		if leaf(k) == "FileType" {
			fileType = fmt.Sprint(v)
		}
	}
	if fileType != "JPEG" && fileType != "PNG" && fileType != "TIFF" && fileType != "WEBP" && fileType != "Extended WEBP" {
		return fail(fmt.Errorf("file contents are %s, not a supported image", fileType))
	}
	// All edits happen on a disposable copy. No failed or unverified edit is published.
	dir, err := os.MkdirTemp(filepath.Dir(path), ".ai-marker-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, "image"+ext)
	if err = copyExclusive(path, staged, 0600); err != nil {
		return fail(err)
	}
	added := map[string]string{SourceTag: SourceBase + s.SourceType}
	args := []string{"-overwrite_original", "-P", "-" + SourceTag + "=" + added[SourceTag]}
	// ExifTool otherwise updates this existing XMP header to its own version.
	// Explicitly retaining the old value keeps the metadata preservation rule strict.
	for k, v := range before {
		if leaf(k) == "XMPToolkit" {
			args = append(args, "-XMP-x:XMPToolkit="+fmt.Sprint(v))
		}
	}
	descriptionSkipped := false
	if s.AddDescription {
		if hasDescription(before) {
			descriptionSkipped = true
		} else {
			added["XMP-dc:Description"] = s.Disclaimer
			args = append(args, "-XMP-dc:Description="+s.Disclaimer)
		}
	}
	args = append(args, "--", staged)
	if _, err = e.run(ctx, args...); err != nil {
		return fail(err)
	}
	after, err := e.Read(ctx, staged)
	if err != nil {
		return fail(err)
	}
	if err = Verify(before, after, added); err != nil {
		return fail(err)
	}
	// Compare EXIF and ICC as raw blocks as well as their decoded values.
	for _, tag := range []string{"EXIF", "ICC_Profile"} {
		b, er := e.run(ctx, "-b", "-"+tag, "--", path)
		if er != nil {
			return fail(er)
		}
		a, er := e.run(ctx, "-b", "-"+tag, "--", staged)
		if er != nil {
			return fail(er)
		}
		if !bytes.Equal(a, b) {
			return fail(fmt.Errorf("existing %s bytes would change; result rejected", tag))
		}
	}
	var oldHash, newHash string
	for k, v := range before {
		if leaf(k) == "ImageDataHash" {
			oldHash = fmt.Sprint(v)
		}
	}
	for k, v := range after {
		if leaf(k) == "ImageDataHash" {
			newHash = fmt.Sprint(v)
		}
	}
	if oldHash == "" || oldHash != newHash {
		return fail(errors.New("image data preservation could not be verified; result rejected"))
	}
	current, err := hashFile(path)
	if err != nil {
		return fail(err)
	}
	if current != r.BeforeSHA256 {
		return fail(errors.New("source changed during processing; result rejected"))
	}
	if err = ctx.Err(); err != nil {
		return fail(err)
	}
	if s.UpdateOriginals {
		backup, er := uniqueCopy(path, path+".before-ai", "", info.Mode())
		if er != nil {
			return fail(er)
		}
		r.Backup = backup
		// ReplaceFileW on Windows performs an atomic replacement; original exists until commit.
		if err = replaceFile(staged, path); err != nil {
			return fail(fmt.Errorf("could not replace original; backup is at %s: %w", backup, err))
		}
		r.Output = path
	} else {
		base := strings.TrimSuffix(path, filepath.Ext(path)) + ".ai-labelled"
		r.Output, err = uniqueCopy(staged, base, ext, info.Mode())
		if err != nil {
			return fail(err)
		}
	}
	// Best effort modification time preservation; no EXIF timestamps are edited.
	_ = os.Chtimes(r.Output, info.ModTime(), info.ModTime())
	r.AfterSHA256, err = hashFile(r.Output)
	if err != nil {
		return fail(err)
	}
	r.Status = "Added"
	r.Detail = "AI declaration added; existing metadata, EXIF bytes and image data verified"
	if descriptionSkipped {
		r.Detail += "; existing description kept"
	}
	return
}
