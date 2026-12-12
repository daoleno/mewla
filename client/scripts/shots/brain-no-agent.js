// A computer with no agent CLI: "No agent on this computer" with the agents' own installers (Install Claude Code,
// Install Codex), the same on the phone as in Mewla for Mac.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/BrainNoAgentApp.tsx" scripts/shots/brain-no-agent.js
await app.waitFor("id:mac-no-agent", { timeout: 20000 });
await app.wait(600);
await shot("1-no-agent");
