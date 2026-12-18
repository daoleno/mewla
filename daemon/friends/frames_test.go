package friends_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/friends"
)

// makeSilentVideo writes a clip with no sound, as a screen recording has.
func makeSilentVideo(t *testing.T, ffmpeg, dir, name, seconds string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	cmd := exec.Command(ffmpeg, "-nostdin", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=12", "-t", seconds, "-c:v", "libx264", "-pix_fmt", "yuv420p", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make video: %v: %s", err, output)
	}
	return path
}

func TestExtractFramesTakesTheEndsAndAnEvenSamplingAsPictures(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	source, dir := t.TempDir(), t.TempDir()
	prepared, err := friends.PrepareMedia(context.Background(), makeSilentVideo(t, ffmpeg, source, "clip.mp4", "10"), dir)
	if err != nil || prepared.Kind != friends.KindVideo {
		t.Fatalf("prepare: %+v %v", prepared, err)
	}
	frames, err := friends.ExtractFrames(context.Background(), prepared, filepath.Join(dir, prepared.File), dir)
	if err != nil {
		t.Fatal(err)
	}
	if frames.Audio {
		t.Fatal("a silent video reported sound")
	}
	if len(frames.Files) != 4 {
		t.Fatalf("frames = %v", frames.Files)
	}
	for _, name := range frames.Files {
		raw, err := os.ReadFile(name)
		if err != nil || len(raw) < 3 || raw[0] != 0xFF || raw[1] != 0xD8 {
			t.Fatalf("%s is not a JPEG: %v", name, err)
		}
	}
	if first, last := filepath.Base(frames.Files[0]), filepath.Base(frames.Files[3]); first != "video-frame-000.0s.jpg" || last != "video-frame-009.9s.jpg" {
		t.Fatalf("first %s last %s", first, last)
	}
}

func TestExtractFramesSaysWhenTheVideoHasSound(t *testing.T) {
	ffmpeg := ffmpegTool(t)
	source, dir := t.TempDir(), t.TempDir()
	prepared, err := friends.PrepareMedia(context.Background(), makeVideo(t, ffmpeg, source, "talk.mp4", "3"), dir)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := friends.ExtractFrames(context.Background(), prepared, filepath.Join(dir, prepared.File), dir)
	if err != nil || !frames.Audio || len(frames.Files) != 2 {
		t.Fatalf("frames = %+v %v", frames, err)
	}
}

// pictureModel answers the picture check and keeps what it was shown.
type pictureModel struct {
	answer func(images []string) string
	looked [][]string
}

func (m *pictureModel) ask(_ context.Context, system, _, _ string, images []string) (json.RawMessage, error) {
	if !strings.HasPrefix(system, "You check pictures") {
		return nil, errors.New("unexpected ask")
	}
	for _, image := range images {
		if _, err := os.Stat(image); err != nil {
			return nil, err
		}
	}
	m.looked = append(m.looked, images)
	if m.answer == nil {
		return json.RawMessage(`{"clean":true,"reason":"a drawing","frames":[]}`), nil
	}
	return json.RawMessage(m.answer(images)), nil
}

// videoChecks are Checks whose preparation makes one "video" and whose
// frames are n pictures named by their second, so no ffmpeg is needed.
func videoChecks(t *testing.T, model *pictureModel, seconds []float64, audio bool) *friends.Checks {
	t.Helper()
	return &friends.Checks{
		Check: model.ask, Scratch: t.TempDir(),
		Prepare: func(_ context.Context, _ []string, dir string) ([]friends.MediaFile, error) {
			return []friends.MediaFile{{File: "clip.mp4", Kind: friends.KindVideo}}, os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte("v"), 0o600)
		},
		Frames: func(_ context.Context, _ friends.MediaFile, _, dir string) (friends.VideoFrames, error) {
			var out friends.VideoFrames
			for _, second := range seconds {
				name := filepath.Join(dir, fmt.Sprintf("video-frame-%05.1fs.jpg", second))
				if err := os.WriteFile(name, []byte("jpg"), 0o600); err != nil {
					t.Fatal(err)
				}
				out.Files = append(out.Files, name)
			}
			out.Audio = audio
			return out, nil
		},
	}
}

func checkVideo(checks *friends.Checks) (bool, string) {
	return checks.Pictures(context.Background(), "A short clip of the drawing.", []string{"/x/clip.mp4"}, friends.FinishedWork{ID: "w", Title: "Clip"})
}

func TestAVideoPassesWhenEveryFrameDoes(t *testing.T) {
	model := &pictureModel{}
	if clean, why := checkVideo(videoChecks(t, model, []float64{0, 3, 6, 9}, false)); !clean {
		t.Fatalf("held: %s", why)
	}
	if len(model.looked) != 1 || len(model.looked[0]) != 4 {
		t.Fatalf("the check looked at %v", model.looked)
	}
}

func TestAVideoIsHeldWhenOneFrameLeaks(t *testing.T) {
	model := &pictureModel{answer: func(images []string) string {
		return `{"clean":false,"reason":"a terminal shows a path","frames":["` + filepath.Base(images[2]) + `"]}`
	}}
	clean, why := checkVideo(videoChecks(t, model, []float64{0, 3, 6, 9}, false))
	if clean || !strings.Contains(why, "video check") || !strings.Contains(why, "a terminal shows a path") || !strings.Contains(why, "frame at 6.0 s") {
		t.Fatalf("clean %v, why = %q", clean, why)
	}
}

func TestAVideoIsHeldWhenTheCheckNamesFramesButCallsItClean(t *testing.T) {
	model := &pictureModel{answer: func(images []string) string {
		return `{"clean":true,"reason":"fine","frames":["` + filepath.Base(images[0]) + `"]}`
	}}
	if clean, _ := checkVideo(videoChecks(t, model, []float64{0, 3}, false)); clean {
		t.Fatal("passed a video the check named a frame of")
	}
}

func TestAVideoWithSoundOrWithoutFramesIsHeld(t *testing.T) {
	model := &pictureModel{}
	if clean, why := checkVideo(videoChecks(t, model, []float64{0, 3}, true)); clean || !strings.Contains(why, "sound") || len(model.looked) != 0 {
		t.Fatalf("clean %v why %q looked %v", clean, why, model.looked)
	}
	if clean, _ := checkVideo(videoChecks(t, model, nil, false)); clean {
		t.Fatal("passed a video with no frames")
	}
}
