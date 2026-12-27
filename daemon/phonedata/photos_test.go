package phonedata

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// album is a phone with photos on it: it answers photos requests and remembers them.
type album struct {
	*fakePhone
	f     *fixture
	asked []photosAsk
	files map[string]string // id to its original bytes
	name  string
	reply func(photosAsk) *Result
}

func photosOn() KindState {
	return KindState{Kind: KindPhotos, Since: 1, Allowed: []string{"photos", "videos", "places"}, Background: true}
}

func (f *fixture) album(kinds ...KindState) *album {
	a := &album{f: f, files: map[string]string{}, name: "IMG_1.jpg"}
	a.fakePhone = f.connect("d1", nil, kinds...)
	a.fakePhone.raw = func(r Request) Result {
		var ask photosAsk
		if err := json.Unmarshal(r.Args, &ask); err != nil {
			f.Error(err)
		}
		a.asked = append(a.asked, ask)
		if a.reply != nil {
			if out := a.reply(ask); out != nil {
				return *out
			}
		}
		switch ask.Op {
		case "find":
			return Result{OK: true, Data: json.RawMessage(`{"items":[{"id":"7","taken":"2026-03-09T10:00:00+08:00","kind":"photo"}],"total":1}`)}
		case "small", "original":
			body, ok := a.files[ask.ID]
			if !ok {
				return Result{Code: CodeFailed, Error: "That photo is no longer on the phone"}
			}
			size := len(body)
			end := min(size, int(ask.Offset)+4)
			data, _ := json.Marshal(photoPart{Name: a.name, Type: "image/jpeg", Size: int64(size), Bytes: base64.StdEncoding.EncodeToString([]byte(body[ask.Offset:end]))})
			return Result{OK: true, Data: data}
		case "trash":
			data, _ := json.Marshal(map[string]any{"moved": len(ask.IDs)})
			return Result{OK: true, Data: data}
		}
		return Result{Code: CodeFailed, Error: "?"}
	}
	return a
}

func (f *fixture) photos(tool string, args map[string]any) (map[string]any, error) {
	raw, err := f.m.Invoke(context.Background(), tool, args)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		f.Fatal(err)
	}
	return out, nil
}

func (f *fixture) kept() []string {
	var names []string
	entries, _ := os.ReadDir(filepath.Join(f.dir, photosDir))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestFindingPhotosAsksForWhatWasSaidAndCopiesNothing(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	out, err := f.photos("photos_find", map[string]any{"from": "2026-03-01", "to": "2026-03-09", "album": "Camera", "kind": "photos",
		"near": map[string]any{"lat": 35.0, "lon": 135.7, "radius_km": 20.0}})
	if err != nil {
		t.Fatal(err)
	}
	got := a.asked[0]
	if got.Op != "find" || got.From != "2026-03-01" || got.To != "2026-03-09" || got.Album != "Camera" || got.Kind != "photos" || got.Limit != photosDefault || got.Near == nil || got.Near.RadiusKm != 20 {
		t.Fatalf("asked %+v", got)
	}
	if out["phone"] != "Pixel 8" || len(out["items"].([]any)) != 1 {
		t.Fatalf("answer %+v", out)
	}
	if len(f.kept()) != 0 {
		t.Fatalf("copied %v", f.kept())
	}
}

func TestPhotoQuestionsThatMakeNoSenseNeverReachThePhone(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	for name, q := range map[string]struct {
		tool string
		args map[string]any
	}{
		"backwards":       {"photos_find", map[string]any{"from": "2026-03-05", "to": "2026-03-01"}},
		"no such day":     {"photos_find", map[string]any{"from": "2026-02-31"}},
		"not on earth":    {"photos_find", map[string]any{"near": map[string]any{"lat": 95.0, "lon": 1.0}}},
		"no latitude":     {"photos_find", map[string]any{"near": map[string]any{"lon": 1.0}}},
		"nothing chosen":  {"photos_look", map[string]any{"ids": []any{}}},
		"too many looks":  {"photos_look", map[string]any{"ids": []any{"1", "2", "3", "4", "5", "6", "7"}}},
		"an id that is a": {"photos_look", map[string]any{"ids": []any{"../7"}}},
	} {
		if _, err := f.photos(q.tool, q.args); code(err) != CodeBad {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(a.asked) != 0 {
		t.Fatalf("asked %+v", a.asked)
	}
}

func TestLookingBringsSmallPicturesToAPrivateFolderForADay(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	a.files["7"], a.files["8"] = "small seven", "small eight"
	out, err := f.photos("photos_look", map[string]any{"ids": []any{"7", "8", "7", "9"}})
	if err != nil {
		t.Fatal(err)
	}
	pictures := out["pictures"].([]any)
	if len(pictures) != 3 {
		t.Fatalf("%+v", pictures)
	}
	first := pictures[0].(map[string]any)
	body, err := os.ReadFile(first["path"].(string))
	if err != nil || string(body) != "small seven" {
		t.Fatalf("%q %v", body, err)
	}
	info, _ := os.Stat(first["path"].(string))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	// One that is gone does not cost the others.
	if gone := pictures[2].(map[string]any); gone["error"] == nil || gone["path"] != nil {
		t.Fatalf("%+v", gone)
	}
	for _, ask := range a.asked {
		if ask.Op != "small" {
			t.Fatalf("asked for %s", ask.Op)
		}
	}
	f.now = time.Now().Add(photosKeep + time.Minute)
	f.m.prunePhotos()
	if len(f.kept()) != 0 {
		t.Fatalf("still there: %v", f.kept())
	}
}

func TestAnOriginalComesInPartsUnderASafeName(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	a.files["7"], a.name = "0123456789", "../../.ssh/authorized keys\n.jpg"
	out, err := f.photos("photos_original", map[string]any{"ids": []any{"7"}})
	if err != nil {
		t.Fatal(err)
	}
	picture := out["files"].([]any)[0].(map[string]any)
	path := picture["path"].(string)
	if filepath.Dir(path) != filepath.Join(f.dir, photosDir) || strings.ContainsAny(filepath.Base(path), "/\n ") || !strings.HasSuffix(path, ".jpg") {
		t.Fatalf("path %q", path)
	}
	if body, _ := os.ReadFile(path); string(body) != "0123456789" {
		t.Fatalf("%q", body)
	}
	if len(a.asked) != 3 || a.asked[2].Offset != 8 {
		t.Fatalf("asked %+v", a.asked)
	}
}

func TestAnOriginalThatChangesOnTheWayOrIsTooBigLeavesNothing(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	part := func(size int64, bytes string) *Result {
		data, _ := json.Marshal(photoPart{Name: "a.mp4", Type: "video/mp4", Size: size, Bytes: base64.StdEncoding.EncodeToString([]byte(bytes))})
		return &Result{OK: true, Data: data}
	}
	for name, reply := range map[string]func(photosAsk) *Result{
		"too big":   func(photosAsk) *Result { return part(photosMaxOriginal+1, "abcd") },
		"changed":   func(ask photosAsk) *Result { return part(10+ask.Offset, "abcd") },
		"runs over": func(photosAsk) *Result { return part(6, "abcd") },
		"stalls":    func(photosAsk) *Result { return part(6, "") },
	} {
		a.reply = reply
		if _, err := f.photos("photos_original", map[string]any{"ids": []any{"7"}}); err == nil {
			t.Errorf("%s: no error", name)
		} else if strings.Contains(err.Error(), "a.mp4") { // refusals stay in the account's history
			t.Errorf("%s: names the file: %v", name, err)
		}
		if len(f.kept()) != 0 {
			t.Errorf("%s: left %v", name, f.kept())
		}
	}
}

func TestDisconnectTakesThePicturesAlongAlsoOnesOnTheirWay(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	a.files["7"] = "abcdefgh"
	if _, err := f.photos("photos_look", map[string]any{"ids": []any{"7"}}); err != nil {
		t.Fatal(err)
	}
	f.m.Drop(KindPhotos)
	if len(f.kept()) != 0 {
		t.Fatalf("left %v", f.kept())
	}
	f = open(t)
	a = f.album(photosOn())
	a.files["7"] = "abcdefgh"
	a.reply = func(ask photosAsk) *Result {
		if ask.Offset == 4 {
			f.m.Drop(KindPhotos)
		}
		return nil
	}
	if _, err := f.photos("photos_look", map[string]any{"ids": []any{"7"}}); err == nil {
		t.Fatal("a picture came in after Disconnect")
	}
	if len(f.kept()) != 0 {
		t.Fatalf("left %v", f.kept())
	}
}

func TestDeletingIsThePhonesOwnQuestion(t *testing.T) {
	f := open(t)
	a := f.album(photosOn())
	out, err := f.photos("photos_delete", map[string]any{"ids": []any{"7", "8"}})
	if err != nil || out["moved"] != 2.0 || len(a.asked[0].IDs) != 2 {
		t.Fatalf("%+v %v %+v", out, err, a.asked)
	}
	a.reply = func(photosAsk) *Result { return &Result{OK: true, Data: json.RawMessage(`{"moved":0}`)} }
	if out, err = f.photos("photos_delete", map[string]any{"ids": []any{"7"}}); err != nil || !strings.Contains(out["note"].(string), "said no") {
		t.Fatalf("%+v %v", out, err)
	}
	a.reply = func(photosAsk) *Result { return &Result{Code: CodeOpenApp} }
	if _, err = f.photos("photos_delete", map[string]any{"ids": []any{"7"}}); code(err) != CodeOpenApp || !strings.Contains(err.Error(), "open Mewla") {
		t.Fatal(err)
	}
}

func TestPhotosAndHealthAreConnectedApart(t *testing.T) {
	f := open(t)
	f.album(photosOn())
	if _, err := f.ask(nil); code(err) != CodeNotConnected {
		t.Fatal(err)
	}
	if got := Tools([]string{KindPhotos}); len(got) != 4 || got[0].Name != "photos_find" || !got[0].Read || got[3].Name != "photos_delete" || got[3].Read {
		t.Fatalf("%+v", got)
	}
	f2 := open(t)
	f2.connect("d1", steps("1"), health(1))
	if _, err := f2.photos("photos_find", nil); code(err) != CodeNotConnected {
		t.Fatal(err)
	}
}
