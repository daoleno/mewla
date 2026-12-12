package friends

import "testing"

func TestFrameTimesCoverTheVideoFromEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		seconds float64
		want    int
	}{
		{0, 0}, {0.5, 1}, {1.5, 2}, {3, 2}, {5, 3}, {10, 4}, {24, 7}, {60, 14},
	} {
		times := frameTimes(tc.seconds)
		if len(times) != tc.want {
			t.Errorf("%.1f s: %d frames %v, want %d", tc.seconds, len(times), times, tc.want)
			continue
		}
		if len(times) == 0 {
			continue
		}
		if times[0] != 0 {
			t.Errorf("%.1f s: first frame at %v", tc.seconds, times[0])
		}
		if tc.want > 1 && times[len(times)-1] < tc.seconds-0.15 {
			t.Errorf("%.1f s: last frame at %v, not at the end", tc.seconds, times[len(times)-1])
		}
		for i := 1; i < len(times); i++ {
			if times[i]-times[i-1] < 1 {
				t.Errorf("%.1f s: frames %v too close", tc.seconds, times)
			}
		}
	}
}

func TestFrameNamesCarryTheirSecond(t *testing.T) {
	if second, ok := frameSecond(frameName(6.6)); !ok || second != 6.6 {
		t.Fatalf("second = %v %v", second, ok)
	}
	if _, ok := frameSecond("picture.jpg"); ok {
		t.Fatal("a picture is not a frame")
	}
}
