package friends_test

import (
	"context"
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

// videoConsiderer is a Considerer whose preparation makes one "video" and whose
// frames are n pictures named by their second, so no ffmpeg is needed.
func videoConsiderer(t *testing.T, model *fakeModel, seconds []float64, audio bool) *friends.Considerer {
	t.Helper()
	scratch := t.TempDir()
	return &friends.Considerer{
		Ask: model.ask, MediaAllowed: true, Scratch: scratch,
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

func videoWork() friends.FinishedWork {
	return friends.FinishedWork{ID: "w", Title: "Clip", Media: []string{"/x/clip.mp4"}}
}

func TestConsiderPostsAVideoWhenEveryFramePasses(t *testing.T) {
	model := &fakeModel{decide: postAnswer("A short clip of the drawing.", "m1")}
	plan, err := videoConsiderer(t, model, []float64{0, 3, 6, 9}, false).Consider(context.Background(), "g", videoWork(), nil, nil)
	if err != nil || plan.Outcome != friends.PlanPost || len(plan.Media) != 1 {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if len(model.looked) != 1 || len(model.looked[0]) != 4 {
		t.Fatalf("the check looked at %v", model.looked)
	}
}

func TestConsiderKeepsTheVideoWhenOneFrameLeaks(t *testing.T) {
	model := &fakeModel{decide: postAnswer("A short clip of the drawing.", "m1")}
	model.pictures = func(_ string, images []string) (string, error) {
		return `{"clean":false,"reason":"a terminal shows a path","frames":["` + filepath.Base(images[2]) + `"]}`, nil
	}
	plan, err := videoConsiderer(t, model, []float64{0, 3, 6, 9}, false).Consider(context.Background(), "g", videoWork(), nil, nil)
	if err != nil || plan.Outcome != friends.PlanDraft {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if !strings.Contains(plan.Why, "video check") || !strings.Contains(plan.Why, "a terminal shows a path") || !strings.Contains(plan.Why, "frame at 6.0 s") {
		t.Fatalf("why = %q", plan.Why)
	}
}

func TestConsiderKeepsTheVideoWhenTheCheckNamesFramesButCallsItClean(t *testing.T) {
	model := &fakeModel{decide: postAnswer("A clip.", "m1")}
	model.pictures = func(_ string, images []string) (string, error) {
		return `{"clean":true,"reason":"fine","frames":["` + filepath.Base(images[0]) + `"]}`, nil
	}
	plan, _ := videoConsiderer(t, model, []float64{0, 3}, false).Consider(context.Background(), "g", videoWork(), nil, nil)
	if plan.Outcome != friends.PlanDraft {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestConsiderKeepsAVideoWithSoundAndOneWithoutFrames(t *testing.T) {
	model := &fakeModel{decide: postAnswer("A clip.", "m1")}
	plan, _ := videoConsiderer(t, model, []float64{0, 3}, true).Consider(context.Background(), "g", videoWork(), nil, nil)
	if plan.Outcome != friends.PlanDraft || !strings.Contains(plan.Why, "sound") || len(model.looked) != 0 {
		t.Fatalf("plan = %+v looked %v", plan, model.looked)
	}
	plan, _ = videoConsiderer(t, model, nil, false).Consider(context.Background(), "g", videoWork(), nil, nil)
	if plan.Outcome != friends.PlanDraft {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestConsiderKeepsAVideoWhenPicturesAreNotAllowed(t *testing.T) {
	model := &fakeModel{decide: postAnswer("A clip.", "m1")}
	considerer := videoConsiderer(t, model, []float64{0, 3}, false)
	considerer.MediaAllowed = false
	plan, _ := considerer.Consider(context.Background(), "g", videoWork(), nil, nil)
	if plan.Outcome != friends.PlanDraft || len(model.looked) != 0 {
		t.Fatalf("plan = %+v looked %v", plan, model.looked)
	}
}
