// A Workspace folder of long names (--entry ui/fixture/FilesListApp.tsx): one row a file, the tile beside its name,
// the name cut in the middle so its end and extension stay, the size under it.
await app.waitFor("id:workspace-rows", { timeout: 30000 });
await app.wait(1500);
await shot("files-list");
