// Google Workspace, an account at a time (--entry ui/fixture/GoogleAccountsApp.tsx): the accounts, one whose grant left
// Calendar changes out (one line, Grant); adding another asks which account; its client is made as it; sign-in goes to it;
// "Use another account" adds one. (The copied "Access blocked" line: Plugins.test.tsx.)
await app.waitFor("id:home-cat", { timeout: 20000 });
await app.press("id:home-cat");
await app.waitFor("text:Extensions", { timeout: 10000 });
await app.press("text:Extensions");
await app.waitFor("text:Google Workspace", { timeout: 10000 });
await app.press("text:Google Workspace");
await app.waitFor("text:sam@studio.example", { timeout: 10000 });
await app.press("text:sam@studio.example");
await app.waitFor("text:Google didn't allow Calendar changes", { timeout: 10000 });
await app.wait(300);
await shot("1-grant-line");
await app.press("id:add-another");
await app.waitFor("id:google-account", { timeout: 10000 });
await app.type("id:google-account", "sam@work.example");
await app.wait(300);
await shot("2-which-account");
await app.press("id:google-account-continue");
await app.waitFor("text:Create a client for sam@work.example", { timeout: 10000 });
await app.wait(300);
await shot("3-client-as-that-account");
await app.paste("id:google-client-id", { text: JSON.stringify({ installed: { client_id: "123456789012-example.apps.googleusercontent.com", client_secret: "example-only-secret" } }) });
await app.press("id:sign-in-code-continue");
await app.waitFor("text:Sign in as sam@work.example", { timeout: 10000 });
await app.wait(300);
await shot("4-sign-in-as");
