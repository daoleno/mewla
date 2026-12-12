package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
)

// friendsReportsPages bounds how many pages one call reads.
const friendsReportsPages = 20

// friendsReportsClient is the signed client the reports command reads with;
// tests replace it.
var friendsReportsClient = func(stateDir string) (*friends.Client, error) {
	local, err := friendsLocal(stateDir)
	if err != nil {
		return nil, err
	}
	return friends.NewClient(local.StateDir, local.Auth)
}

// friendsReports reads the reports filed on the Friends service after a
// cursor. Only the service's operators may, signed in as this computer's
// Mewla account; Friends need not be on. -json prints the reports with the
// cursor to pass next time.
func friendsReports(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("reports", stderr)
	after := fs.String("after", "", `cursor: the "next" of the previous call, or a time in Unix milliseconds; empty is from the start`)
	asJSON := fs.Bool("json", false, "print JSON: reports, and next to pass as -after")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: mewla friends reports [-after <cursor>] [-json]")
	}
	client, err := friendsReportsClient(*stateDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	all := friends.ReportsPage{Reports: []friends.Report{}, Next: *after}
	for range friendsReportsPages {
		page, err := client.Reports(ctx, all.Next)
		if err != nil {
			return err
		}
		all.Reports = append(all.Reports, page.Reports...)
		all.Next, all.More = page.Next, page.More
		if !page.More {
			break
		}
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(all)
	}
	for _, report := range all.Reports {
		fmt.Fprintln(stdout, formatFriendsReport(report))
	}
	if len(all.Reports) == 0 {
		fmt.Fprintln(stdout, "No reports.")
	}
	if all.More {
		fmt.Fprintf(stdout, "More after -after %s\n", all.Next)
	}
	return nil
}

func formatFriendsReport(r friends.Report) string {
	var b strings.Builder
	hidden := "not hidden"
	if r.Hidden {
		hidden = "hidden"
	}
	people := "person"
	if r.Reporters != 1 {
		people = "people"
	}
	fmt.Fprintf(&b, "%s %s reported %s: %q (%d %s reported it; %s)",
		time.UnixMilli(r.CreatedAt).UTC().Format(time.RFC3339), r.Kind, r.TargetID, r.Reason, r.Reporters, people, hidden)
	if !r.Exists {
		b.WriteString("\n  already deleted")
	}
	if r.Link != "" {
		fmt.Fprintf(&b, "\n  %s", r.Link)
	}
	if r.Author != "" || r.Text != "" {
		fmt.Fprintf(&b, "\n  @%s: %q", r.Author, r.Text)
	}
	return b.String()
}
