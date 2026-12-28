package brain

import "testing"

func TestNotThePersonsRows(t *testing.T) {
	store := &Store{}
	for _, c := range []struct {
		id, body string
		machine  bool
	}{
		{"watch:triage:f593", `<mewla_watch kind="triage" count="1">`, true},
		{"agent:req:0", `<mewla_agent_message agent="a">`, true},
		{"computer:out:peer:m_1:1", `<mewla_computer_message id="m_1">`, true},
		{connectedReceipt + "1", "Photos are connected.", true},
		{"5f0c", `<mewla_computer_message from="mac">done`, true},
		{"5f0d", `<zen_work_event> {"event_id":"x"}`, true},
		{"5f0e", "<mewla_work_event>\n{}", true},
		{"5f0f", "ship it", false},
		{"ask-answer:a:b", "yes", false},
		{"telegram:1", "what is <mewla_watch about?", false},
		// A notification the person pasted and asked about is their message.
		{"5f10", "<task-notification>\n<task-id>a</task-id>\n</task-notification>\n\ncan this get a proper UI?", false},
		{"5f11", "<mewla_attachments>\n</mewla_attachments>\nsee this", false},
	} {
		if got := store.NotThePersons(c.id, c.body); got != c.machine {
			t.Errorf("NotThePersons(%q, %q) = %v", c.id, c.body, got)
		}
	}
}
