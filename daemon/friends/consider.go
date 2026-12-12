package friends

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Plan outcomes: what should become of one finished Work.
const (
	// PlanNothing: no post. The usual answer.
	PlanNothing = "nothing"
	// PlanPost: the post passed every check and may leave unread.
	PlanPost = "post"
	// PlanDraft: a post the checks would not let out unread; the person
	// reads it first.
	PlanDraft = "draft"
	// PlanRefused: the decision wrote a post the scrubber refuses. Nothing
	// is kept, and nothing is rewritten to get past it.
	PlanRefused = "refused"
)

// Plan is what Consider decided for one Work.
type Plan struct {
	Outcome string
	Text    string
	// Media are the Work's files the post carries (sources, not prepared).
	Media []string
	// Why is one line for the log: the decision's reason, or what kept it.
	Why string
}

// Considerer runs the whole path a finished Work takes before anything
// leaves: the decision, the scrubber, the privacy check and, for pictures, the
// picture check, which looks at a video through frames taken across it. Every check that does not answer "clean" keeps the post as a
// draft; nothing is ever rewritten to get past a check.
type Considerer struct {
	// Ask is the decision's model; Check, when set, is the checks' (they
	// may think harder than the decision does).
	Ask   AskFunc
	Check AskFunc
	// Scrub is the deterministic scrubber with this computer's vocabulary.
	Scrub func(text string) []Finding
	// Private are this computer's private names, for the privacy check.
	Private []string
	// Public are the projects the person declared public. A post may name
	// them, and pictures of their own interface and design are judged by the
	// picture check with that in view. Every other check still applies.
	Public []string
	// MediaAllowed is whether the person lets auto posts carry pictures.
	MediaAllowed bool
	// Prepare prepares media into dir (metadata stripped); the picture check
	// looks at what would really go out.
	Prepare func(ctx context.Context, sources []string, dir string) ([]MediaFile, error)
	// Scratch is where prepared copies are made for the check.
	Scratch string
	// Frames takes a prepared video's frames for the picture check (default
	// ExtractFrames, which needs ffmpeg); tests replace it.
	Frames func(ctx context.Context, video MediaFile, videoPath, dir string) (VideoFrames, error)
}

// Consider decides what becomes of work. An error means the decision itself
// could not be made (the model did not answer) and nothing was decided; a
// check that cannot answer is not an error but a draft.
func (c *Considerer) Consider(ctx context.Context, guidance string, work FinishedWork, posted, deleted []string) (Plan, error) {
	work.Public = c.Public
	work.Names = withoutNames(work.Names, c.Public)
	decision, err := Decide(ctx, c.Ask, guidance, work, posted, deleted)
	if err != nil {
		return Plan{}, err
	}
	if !decision.Post {
		return Plan{Outcome: PlanNothing, Why: decision.Why}, nil
	}
	plan := Plan{Outcome: PlanDraft, Text: decision.Text, Media: decision.MediaPaths(work), Why: decision.Why}
	if c.Scrub != nil {
		if findings := c.Scrub(plan.Text); len(findings) > 0 {
			return Plan{Outcome: PlanRefused, Text: plan.Text, Why: (&RefusedError{Findings: findings}).Error()}, nil
		}
	}
	verdict, err := CheckPrivacy(ctx, c.checker(), plan.Text, work, c.Private)
	switch {
	case err != nil:
		plan.Why = "the privacy check did not answer: " + clipText(err.Error(), 160)
		return plan, nil
	case !verdict.Clean:
		plan.Why = "the privacy check kept it: " + clipText(verdict.Reason, 200)
		return plan, nil
	}
	if len(plan.Media) == 0 {
		plan.Outcome, plan.Why = PlanPost, firstNonEmptyText(decision.Why, verdict.Reason)
		return plan, nil
	}
	if !c.MediaAllowed {
		plan.Why = "auto-post may not attach pictures or video; the person can allow it"
		return plan, nil
	}
	clean, why := c.checkPictures(ctx, plan.Text, plan.Media, work)
	if !clean {
		plan.Why = why
		return plan, nil
	}
	plan.Outcome, plan.Why = PlanPost, firstNonEmptyText(decision.Why, why)
	return plan, nil
}

// withoutNames drops the names the person declared public from what the Work
// touched: the privacy check holds a post to the rest.
func withoutNames(names, public []string) []string {
	drop := map[string]bool{strings.ToLower(PlatformName): true}
	for _, name := range public {
		drop[squash(name)] = true
	}
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if !drop[squash(name)] {
			kept = append(kept, name)
		}
	}
	return kept
}

func (c *Considerer) checker() AskFunc {
	if c.Check != nil {
		return c.Check
	}
	return c.Ask
}

// checkPictures prepares the pictures as they would go out and asks the
// picture check about them.
func (c *Considerer) checkPictures(ctx context.Context, text string, sources []string, work FinishedWork) (bool, string) {
	if c.Prepare == nil {
		return false, "pictures cannot be prepared here"
	}
	dir, err := os.MkdirTemp(c.Scratch, "check-")
	if err != nil {
		return false, "pictures could not be prepared: " + err.Error()
	}
	defer os.RemoveAll(dir)
	files, err := c.Prepare(ctx, sources, dir)
	if err != nil {
		return false, "pictures could not be prepared: " + clipText(err.Error(), 160)
	}
	images := make([]string, 0, len(files))
	video := false
	for _, file := range files {
		path := dir + string(os.PathSeparator) + file.File
		if file.Kind != KindVideo {
			images = append(images, path)
			continue
		}
		// The video goes out whole, so the check looks at frames taken across
		// the copy that would go out, every one of them as a picture.
		video = true
		frames := c.Frames
		if frames == nil {
			frames = ExtractFrames
		}
		taken, err := frames(ctx, file, path, dir)
		if err != nil {
			return false, "the video's frames could not be taken: " + clipText(err.Error(), 160)
		}
		if taken.Audio {
			return false, "the video has sound, which the check cannot hear"
		}
		if len(taken.Files) == 0 {
			return false, "the video's frames could not be taken"
		}
		images = append(images, taken.Files...)
	}
	verdict, err := CheckMedia(ctx, c.checker(), text, images, work, c.Private)
	what := "the picture check"
	if video {
		what = fmt.Sprintf("the video check (%d frames)", len(images))
	}
	switch {
	case err != nil:
		return false, what + " did not answer: " + clipText(err.Error(), 160)
	case !verdict.Clean || len(verdict.Frames) > 0:
		return false, what + " kept it: " + clipText(verdict.Reason, 200) + leakingFrames(verdict.Frames)
	}
	return true, verdict.Reason
}

// leakingFrames names, for the log, the pictures the check said leak, as
// seconds into the video when they are a video's frames.
func leakingFrames(names []string) string {
	var seen []string
	for _, name := range names {
		if second, ok := frameSecond(name); ok {
			name = fmt.Sprintf("frame at %.1f s", second)
		} else {
			name = filepath.Base(name)
		}
		seen = append(seen, name)
	}
	if len(seen) == 0 {
		return ""
	}
	return " [" + strings.Join(seen, ", ") + "]"
}

func firstNonEmptyText(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
