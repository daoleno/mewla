package computers

import "testing"

func TestOSReleaseID(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"NAME=\"Manjaro Linux\"\nID=manjaro\nID_LIKE=arch\n", "manjaro"},
		{"PRETTY_NAME=\"Ubuntu 24.04 LTS\"\nID=\"ubuntu\"\nVERSION_ID=\"24.04\"\n", "ubuntu"},
		{"ID='Fedora'\n", "fedora"},
		{"ID_LIKE=debian\nNAME=Thing\n", ""},
		{"", ""},
	} {
		if got := osReleaseID(tc.text); got != tc.want {
			t.Errorf("osReleaseID(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}
