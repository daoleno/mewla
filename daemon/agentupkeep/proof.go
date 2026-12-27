package agentupkeep

import (
	"context"
	"fmt"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// checkProof names both the installation and the exact artifact checked.
// A version label in an older journal conveys no authority by itself.
type checkProof struct {
	Place    agentcopy.Copy `json:"place"`
	Version  string         `json:"version"`
	Digest   string         `json:"digest"`
	Source   string         `json:"source,omitempty"`
	Previous string         `json:"previous,omitempty"`
	From     string         `json:"from,omitempty"`
}

func (p *checkProof) matches(c agentcopy.Copy, version, digest string) bool {
	return p != nil && !c.Unconfirmed && !p.Place.Unconfirmed && samePlace(p.Place, c) && p.Version == version && digest != "" && p.Digest == digest
}

func (r *record) clearProof() {
	r.Passed, r.Resumed, r.ResumedFrom, r.Closed = "", "", "", ""
	r.Proof = nil
}

func (k *keeper) identifies(c agentcopy.Copy, version string, p *checkProof) bool {
	if p == nil || c.Unconfirmed {
		return false
	}
	hash, err := k.identify(c.Program)
	return err == nil && p.matches(c, version, hash)
}

// A service and the CLI can share a trial only when the actual command now
// on disk is the artifact already tried, from the very same source.
func (k *keeper) serviceTrial(ctx context.Context, c agentcopy.Copy, version, dir, path string, r *record) *trouble {
	if r.Proof != nil && r.Proof.Source == fmt.Sprintf("%T", k.serviceSource) && k.identifies(c, version, r.Proof) {
		return nil
	}
	trialRecord := record{Copy: c, Version: r.Version}
	_, failed := k.tried(ctx, k.serviceSource, version, c.Program, dir, path, &trialRecord)
	if failed != nil && trialRecord.Skipped != "" {
		r.Skipped = trialRecord.Skipped
	}
	return failed
}
