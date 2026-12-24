package computers

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAMessageLostInALinkDropIsSettled: the owner, 12-24, on a link that loses
// packets: a message sent as the link went stood as a clock for two minutes and
// was then the person's to send again. Asked again by its receipt it arrives
// once; one nobody can tell about is never called unsent.
func TestAMessageLostInALinkDropIsSettled(t *testing.T) {
	defer func(a, b time.Duration) { inputSettle, inputRetryWait = a, b }(inputSettle, inputRetryWait)
	inputSettle, inputRetryWait = 60*time.Millisecond, time.Millisecond
	sent := &OfflineError{Name: "Mini", Sent: true, Slow: time.Second}
	dropped := &OfflineError{Name: "Mini", Drops: 1}
	refused := errors.New("refused")
	run := func(answers ...error) (int, error) {
		asked := 0
		err := settleInput(func(context.Context) error {
			answer := answers[min(asked, len(answers)-1)]
			asked++
			return answer
		})
		return asked, err
	}
	if asked, err := run(sent, dropped, dropped, nil); asked != 4 || err != nil {
		t.Fatalf("a message the link came back for: asked %d times, %v", asked, err)
	}
	if asked, err := run(sent, refused); asked != 2 || !errors.Is(err, refused) {
		t.Fatalf("a message that computer refused: asked %d times, %v", asked, err)
	}
	if asked, err := run(&OfflineError{Name: "Mini"}); asked != 1 || err.(*OfflineError).Sent {
		t.Fatalf("a computer that is simply away: asked %d times, %v", asked, err)
	}
	if asked, err := run(sent, dropped); asked < 3 || !err.(*OfflineError).Sent {
		t.Fatalf("one that may have arrived: asked %d times, %#v", asked, err)
	}
	if asked, err := run(dropped); asked < 3 || err.(*OfflineError).Sent {
		t.Fatalf("one that never left: asked %d times, %#v", asked, err)
	}
}
