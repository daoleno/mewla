package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestCloudCLIArgsStayLiteral(t *testing.T) {
	q, err := cloudCLIRequest("aws", []string{"--profile", "my profile", "ec2", "describe-instances", "--filters", "Name=tag:Name,Values=$(touch /tmp/must-not-run)", "--mewla-authorize"})
	if err != nil || q.Profile != "my profile" || !q.Authorize || !reflect.DeepEqual(q.CLIArgs, []string{"ec2", "describe-instances", "--filters", "Name=tag:Name,Values=$(touch /tmp/must-not-run)"}) {
		t.Fatal("command argv changed")
	}
	if _, err = cloudCLIRequest("aws", []string{"--profile"}); err == nil {
		t.Fatal("missing profile accepted")
	}
}

func TestGcloudSelectsAccountWithoutPassingCredentialOverride(t *testing.T) {
	q, err := cloudCLIRequest("gcp", []string{"--account", "person@example.com", "projects", "list"})
	if err != nil || q.Profile != "account:person@example.com" || !reflect.DeepEqual(q.CLIArgs, []string{"projects", "list"}) {
		t.Fatal(q, err)
	}
}

// mewla gws --account names the Google account a call runs as; it never
// reaches gws, whose own account options are refused.
func TestGWSAccountFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--account", "paul@work.example", "gmail", "users", "messages", "list"},
		{"gmail", "users", "messages", "list", "--account=paul@work.example"},
	} {
		q, err := cloudCLIRequest("gws", args)
		if err != nil || q.Profile != "paul@work.example" || strings.Join(q.CLIArgs, " ") != "gmail users messages list" {
			t.Fatalf("%v: %+v %v", args, q, err)
		}
	}
	if _, err := cloudCLIRequest("gws", []string{"--account"}); err == nil {
		t.Fatal("--account without an address")
	}
}
