package brain

import _ "embed"

// These provider-neutral templates are release assets. Fresh Brain homes and
// managed-block repair derive product behavior from these repository files;
// runtime private content is never embedded in prompts or release assets.

//go:embed templates/AGENTS.md
var productWorkspaceInstructionsTemplate string

var productWorkspaceInstructions = projectBrainWorkerRoleContract(productWorkspaceInstructionsTemplate)

//go:embed templates/policies/delegation.md
var productDelegationPolicyTemplate string

var productDelegationPolicy = projectBrainWorkerRoleContract(productDelegationPolicyTemplate)

//go:embed templates/policies/engine.md
var productEnginePolicy string

//go:embed templates/policies/handoff.md
var productHandoffPolicy string

//go:embed templates/policies/calendar.md
var productCalendarPolicy string

//go:embed templates/policies/computers.md
var productComputersPolicy string

//go:embed templates/policies/watch.md
var productWatchPolicy string

// FeedGuide is the feed.md everybody starts with: what the feed (daemon/feed)
// brings and how, until the person or Brain changes it.
//
//go:embed templates/feed.md
var FeedGuide string

// FeedGuideName is its place in the workspace.
const FeedGuideName = "feed.md"
