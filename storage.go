package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Centralized local JSON storage mirroring storage.py:
// records at data/<category>/<id>.json, atomic writes, blobs as plain files.

var (
	BaseDir     string
	DataDir     string
	StaticDir   string
	ArchivesDir string
)

func init() {
	BaseDir = findBaseDir()
	DataDir = filepath.Join(BaseDir, "data")
	StaticDir = filepath.Join(BaseDir, "static")
	ArchivesDir = filepath.Join(BaseDir, "archives")
}

func findBaseDir() string {
	if v := os.Getenv("BASE_DIR"); v != "" {
		return v
	}
	if cwd, err := os.Getwd(); err == nil {
		if st, err := os.Stat(filepath.Join(cwd, "static")); err == nil && st.IsDir() {
			return cwd
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if st, err := os.Stat(filepath.Join(dir, "static")); err == nil && st.IsDir() {
			return dir
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return cwd
	}
	return "."
}

func safePath(root, key, suffix string) (string, error) {
	raw := strings.ReplaceAll(key, "\\", "/")
	parts := []string{}
	for _, part := range strings.Split(raw, "/") {
		if part == "" || part == "." {
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return "", &os.PathError{Op: "safe_path", Path: key, Err: os.ErrInvalid}
	}
	for _, part := range parts {
		if part == ".." {
			return "", &os.PathError{Op: "safe_path", Path: key, Err: os.ErrInvalid}
		}
	}
	dir := root
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return filepath.Join(dir, parts[len(parts)-1]+suffix), nil
}

func recordPath(category string, recordID any) string {
	key := IntIDString(recordID)
	if key == "" || key == "." || key == ".." || strings.ContainsAny(key, `/\`) {
		panic("invalid record id: " + key)
	}
	dir := filepath.Join(DataDir, category)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	return filepath.Join(dir, key+".json")
}

// ReadRecord returns one record, or nil when missing/unreadable/non-object.
func ReadRecord(category string, recordID any) Obj {
	path := recordPath(category, recordID)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := DecodeJSONBytes(data)
	if err != nil {
		return nil
	}
	if o, ok := v.(Obj); ok {
		return o
	}
	return nil
}

// WriteRecord atomically persists one record (indent=2 like python).
func WriteRecord(category string, recordID any, record Obj) {
	path := recordPath(category, recordID)
	data := MarshalJSONIndent(record)
	writeFileAtomic(path, data)
}

func writeFileAtomic(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".")
	if err != nil {
		panic(err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		panic(err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		panic(err)
	}
	if err := tmp.Close(); err != nil {
		panic(err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		panic(err)
	}
}

// RecordItem is a (file id, record) pair.
type RecordItem struct {
	ID     string
	Record Obj
}

// IterRecordItems yields every readable record in filename order.
func IterRecordItems(category string) []RecordItem {
	dir := filepath.Join(DataDir, category)
	_ = os.MkdirAll(dir, 0o755)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := []RecordItem{}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		v, err := DecodeJSONBytes(data)
		if err != nil {
			continue
		}
		if o, ok := v.(Obj); ok {
			out = append(out, RecordItem{ID: strings.TrimSuffix(name, ".json"), Record: o})
		}
	}
	return out
}

func IterRecords(category string) []Obj {
	items := IterRecordItems(category)
	out := make([]Obj, 0, len(items))
	for _, it := range items {
		out = append(out, it.Record)
	}
	return out
}

var catNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func RecordCategories() []string {
	entries, err := os.ReadDir(DataDir)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() && catNameRE.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func NextNumericID(category string, start int) int {
	dir := filepath.Join(DataDir, category)
	_ = os.MkdirAll(dir, 0o755)
	largest := start - 1
	entries, err := os.ReadDir(dir)
	if err != nil {
		return largest + 1
	}
	for _, e := range entries {
		stem := strings.TrimSuffix(e.Name(), ".json")
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if IsDigitStr(stem) {
			if n, err := strconv.Atoi(stem); err == nil && n > largest {
				largest = n
			}
		}
	}
	return largest + 1
}

func NextNumericID1(category string) int { return NextNumericID(category, 1) }

func DeleteRecord(category string, recordID any) bool {
	path := recordPath(category, recordID)
	if err := os.Remove(path); err != nil {
		return false
	}
	return true
}

// ---------- blobs ----------

func assetRoot(category string) string {
	if category == "" || strings.Contains(category, "..") || strings.HasPrefix(category, "/") || strings.HasPrefix(category, "\\") {
		panic("invalid asset category: " + category)
	}
	return filepath.Join(DataDir, category)
}

func blobContentType(payload []byte, key string) string {
	if bytes.HasPrefix(payload, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if bytes.HasPrefix(payload, []byte{0xff, 0xd8, 0xff}) {
		return "image/jpeg"
	}
	if bytes.HasPrefix(payload, []byte("GIF8")) {
		return "image/gif"
	}
	if len(payload) >= 12 && string(payload[:4]) == "RIFF" && string(payload[8:12]) == "WEBP" {
		return "image/webp"
	}
	if ct := mime.TypeByExtension(filepath.Ext(key)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func WriteBlob(category, key string, payload []byte) {
	root := assetRoot(category)
	path, err := safePath(root, key, "")
	if err != nil {
		panic(err)
	}
	writeFileAtomic(path, payload)
}

func ReadBlob(category, key string) ([]byte, string, bool) {
	root := assetRoot(category)
	rawPath, err := safePath(root, key, "")
	if err == nil {
		if data, err := os.ReadFile(rawPath); err == nil {
			return data, blobContentType(data, key), true
		}
	}
	jsonPath, err2 := safePath(root, key, ".json")
	if err2 == nil {
		if data, err := os.ReadFile(jsonPath); err == nil {
			var rec map[string]json.RawMessage
			var obj Obj
			if v, err := DecodeJSONBytes(data); err == nil {
				obj = AsObj(v)
			}
			_ = rec
			if obj != nil {
				if encoded, ok := obj["data"].(string); ok {
					payload, err := base64.StdEncoding.DecodeString(encoded)
					if err == nil {
						if declared, ok := obj["contentType"].(string); ok {
							return payload, declared, true
						}
						return payload, blobContentType(payload, key), true
					}
				}
			}
		}
	}
	return nil, "", false
}

func DeleteBlob(category, key string) bool {
	root := assetRoot(category)
	removed := false
	for _, suffix := range []string{".json", ""} {
		path, err := safePath(root, key, suffix)
		if err != nil {
			continue
		}
		if err := os.Remove(path); err == nil {
			removed = true
		}
	}
	return removed
}

// ---------- static ----------

func ReadStatic(key string) ([]byte, bool) {
	path, err := safePath(StaticDir, key, "")
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return data, true
}

// StaticPath resolves a static key to a filesystem path (for serving).
func StaticPath(key string) (string, bool) {
	path, err := safePath(StaticDir, key, "")
	if err != nil {
		return "", false
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return "", false
	}
	return path, true
}

// StaticExists mirrors "asset present" checks.
func StaticExists(key string) bool {
	_, ok := StaticPath(key)
	return ok
}

// StaticGlob lists static files matching dir/*.json sorted (seed helpers).
func StaticGlobJSON(dir string) []string {
	root := filepath.Join(StaticDir, dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = filepath.Join(root, n)
	}
	return out
}

func WriteStatic(key string, payload []byte) {
	path, err := safePath(StaticDir, key, "")
	if err != nil {
		panic(err)
	}
	writeFileAtomic(path, payload)
}
