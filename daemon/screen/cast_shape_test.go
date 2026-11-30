package screen

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"
)

// A backend whose phone-shaped layout fails, as a Mac's did on 11-30 ("couldn't apply the display layout (1001)").
type shapeFails struct {
	*FakeBackend
	err error
}

func (s shapeFails) StartShaped(context.Context, int, int) (Session, error) { return nil, s.err }

// A view whose layout for the phone fails is still a view: the screen shows as it is, and the cast says why, so the
// phone can say so too (not a view with no picture).
func TestAViewWhoseLayoutFailsFallsBackToThePlainScreenAndSaysWhy(t *testing.T) {
	for _, c := range []struct {
		name  string
		err   error
		shape image.Point
		want  string
	}{
		{"the window server refused the layout", errors.New("couldn't apply the display layout (1001)"), image.Pt(363, 660), "layout"},
		{"the display is off and didn't wake", ErrShapeDisplayAsleep, image.Pt(363, 660), "asleep"},
		{"no shape was asked for", errors.New("never called"), image.Point{}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fake := NewFakeBackend(64, 48)
			service := NewServiceWith(t.TempDir(), shapeFails{fake, c.err})
			service.lockPoll = 10 * time.Millisecond
			if err := service.Enable(context.Background(), "phone", "Pixel"); err != nil {
				t.Fatal(err)
			}
			cast, err := service.OpenCast(context.Background(), "phone", nil, false, c.shape)
			if err != nil {
				t.Fatalf("the view didn't fall back to the plain screen: %v", err)
			}
			t.Cleanup(cast.Close)
			if got := cast.ShapeProblem(); got != c.want {
				t.Errorf("ShapeProblem() = %q, want %q", got, c.want)
			}
		})
	}
}
