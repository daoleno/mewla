/** Six computers, one waiting for the person and one away: the lists of the quick switch (fixture/QuickSwitchApp.tsx). */
export const SIX = [
  { id: "a".repeat(64), name: "workbench", os: "linux", distro: "ubuntu", online: true, open: 0 },
  { id: "c".repeat(64), name: "studio", os: "darwin", online: true, open: 0 },
  { id: "d".repeat(64), name: "laptop", os: "darwin", online: true, open: 1 },
  { id: "1".repeat(64), name: "render-box", os: "windows", online: true, open: 0 },
  { id: "2".repeat(64), name: "homelab", os: "linux", distro: "debian", online: true, open: 0 },
  { id: "3".repeat(64), name: "old-mini", os: "darwin", online: false, open: 0 },
] as const;
