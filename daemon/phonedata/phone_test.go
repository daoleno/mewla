package phonedata

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// files is a phone whose files are content by path; asking for "gone" says it is not there.
func (f *fixture) files(content map[string]string) *fakePhone {
	f.Helper()
	p := f.connect("phone", nil, KindState{Kind: KindFiles, Since: 1, Allowed: []string{"files"}, Background: true}, photosOn())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.raw = func(r Request) Result {
		var ask struct {
			Op, Path string
			Offset   int
		}
		_ = json.Unmarshal(r.Args, &ask)
		text, ok := content[ask.Path]
		if ask.Op != "get" || !ok {
			return Result{Code: CodeFailed, Error: "That file is not on the phone"}
		}
		end := min(ask.Offset+4, len(text))
		data, _ := json.Marshal(filePart{Name: filepath.Base(ask.Path), Size: int64(len(text)), Bytes: base64.StdEncoding.EncodeToString([]byte(text[ask.Offset:end]))})
		return Result{OK: true, Data: data}
	}
	return p
}

func TestFilesComeHereWholePrivateAndForADay(t *testing.T) {
	f := open(t)
	f.files(map[string]string{"Download/ticket.pdf": "a ticket to Kyoto", "Documents/ticket.pdf": "another ticket", "Download/../../etc/..": "x"})
	answer, err := f.call("files_get", map[string]any{"paths": []any{"Download/ticket.pdf", "gone.txt", "Documents/ticket.pdf", "Download/../../etc/.."}})
	if err != nil {
		t.Fatal(err)
	}
	files := answer["files"].([]any)
	if len(files) != 4 || answer["notice"] != OutsideNotice {
		t.Fatalf("%v", answer)
	}
	seen := map[string]string{}
	dir := filepath.Join(f.dir, filesDir)
	for _, item := range files {
		file := item.(map[string]any)
		path, _ := file["path"].(string)
		if file["from"] == "gone.txt" {
			if path != "" || !strings.Contains(file["error"].(string), "not on the phone") {
				t.Errorf("gone: %v", file)
			}
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil || filepath.Dir(path) != dir {
			t.Fatalf("%v: %v", file, err)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", path, info.Mode())
		}
		seen[path] = string(raw)
	}
	// Two of one name are two files.
	if len(seen) != 3 {
		t.Errorf("came: %v", seen)
	}
	f.now = time.Now().Add(cameKeep + time.Hour)
	f.m.pruneCame()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("still there after a day: %v", err)
	}
}

func TestDisconnectingFilesLeavesThePictures(t *testing.T) {
	f := open(t)
	f.files(map[string]string{"a.txt": "a"})
	if _, err := f.call("files_get", map[string]any{"paths": []any{"a.txt"}}); err != nil {
		t.Fatal(err)
	}
	pictures := filepath.Join(f.dir, photosDir)
	if err := os.MkdirAll(pictures, 0o700); err != nil {
		t.Fatal(err)
	}
	f.m.Drop(KindFiles)
	if _, err := os.Stat(filepath.Join(f.dir, filesDir)); !os.IsNotExist(err) {
		t.Errorf("the files stayed: %v", err)
	}
	if _, err := os.Stat(pictures); err != nil {
		t.Errorf("the pictures went along: %v", err)
	}
}

func TestEveryKindHasAToolAndAName(t *testing.T) {
	for _, kind := range AllKinds() {
		if len(Tools([]string{kind})) == 0 {
			t.Errorf("%s has no tool", kind)
		}
		if name := KindName(kind); strings.Contains(name, "_") || name == "" {
			t.Errorf("%s is called %q", kind, name)
		}
	}
	if len(AllKinds()) != len(tools) {
		t.Errorf("%d kinds are listed, %d have tools", len(AllKinds()), len(tools))
	}
}

func TestAPictureIsFetchedOnlyAfterItWasTaken(t *testing.T) {
	for name, done := range map[string]bool{"taken": true, "refused": false, "closed": true} {
		f := open(t)
		var ops []string
		p := f.connect("phone", nil, KindState{Kind: KindCamera, Since: 1, Allowed: []string{"camera"}, Background: true})
		p.mu.Lock()
		p.raw = func(r Request) Result {
			var ask struct {
				Op   string
				Wait bool
			}
			_ = json.Unmarshal(r.Args, &ask)
			ops = append(ops, ask.Op)
			if ask.Wait {
				// The camera is still open the first time, and cut Mewla off the second.
				switch {
				case len(ops) == 2:
					return Result{OK: true, Data: json.RawMessage(`{"waiting":true}`)}
				case len(ops) == 3:
					return Result{Code: CodeAway}
				}
				return Result{OK: true, Data: json.RawMessage(map[bool]string{true: `{"none":true}`, false: `{"none":false}`}[name == "closed"])}
			}
			if ask.Op == "take" {
				return Result{OK: true, Data: json.RawMessage(map[bool]string{true: `{"done":true}`, false: `{"done":false}`}[done])}
			}
			return Result{OK: true, Data: json.RawMessage(`{"name":"picture.jpg","type":"image/jpeg","size":3,"bytes":"YWJj"}`)}
		}
		p.mu.Unlock()
		answer, err := f.call("camera_photo", map[string]any{"of": "the label on the router"})
		if err != nil {
			t.Fatal(name, err)
		}
		path, _ := answer["path"].(string)
		if name == "taken" {
			if raw, err := os.ReadFile(path); err != nil || string(raw) != "abc" || filepath.Ext(path) != ".jpg" || len(ops) != 5 {
				t.Errorf("%v, %v: %v", answer, ops, err)
			}
			f.m.Drop(KindCamera)
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("the picture stayed after Disconnect: %v", err)
			}
		} else if path != "" || answer["done"] != false || len(ops) != map[string]int{"refused": 1, "closed": 4}[name] {
			t.Errorf("%s: %v, %v", name, answer, ops)
		}
	}
}
