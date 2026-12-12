// A fresh install whose Brain's agent waits on its own sign-in (12-12 first-reply funnel): the thread keeps Claude's
// question card, and "Sign in to Claude Code" with one Sign in (Brain's terminal, Claude's own login) under it.
//   client/scripts/shots.sh --entry "$PWD/ui/fixture/BrainSignInApp.tsx" scripts/shots/brain-sign-in.js
await app.waitFor("id:brain-cant-start-terminal", { timeout: 20000 });
await app.wait(600);
await shot("1-sign-in");
