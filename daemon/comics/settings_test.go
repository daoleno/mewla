package comics

import "testing"

func TestAskedFindsAComicInTheWordsPeopleUse(t *testing.T) {
	for _, text := range []string{"把电梯那个也画成漫画吧", "Make a comic of it", "make COMICS of these", "これをマンガにして"} {
		if !Asked(text) {
			t.Errorf("%q asks for a comic", text)
		}
	}
	for _, text := range []string{"", "that was comical", "已经放出来了", "find what's taking up the most disk space"} {
		if Asked(text) {
			t.Errorf("%q asks for none", text)
		}
	}
}
