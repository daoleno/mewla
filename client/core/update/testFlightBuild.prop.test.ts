// Bug e118ab01e: a Preview build's marketing version is its train (0.4 for every 0.4.x), so ordering TestFlight
// builds by version first offered the installed build again, or hid a newer one. Property: whatever the two
// versions say (a train X.Y or a release X.Y.Z), TestFlight offers something newer exactly when its build number is higher.
import { expect, test } from "bun:test";
import fc from "fast-check";
import { isNewerTestFlightBuild } from "./appUpdate";

const part = fc.integer({ min: 0, max: 12 });
const version = fc.oneof(
  fc.tuple(part, part).map(([major, minor]) => `${major}.${minor}`),
  fc.tuple(part, part, part).map(([major, minor, patch]) => `${major}.${minor}.${patch}`),
);
const build = fc.integer({ min: 40_000, max: 40_012 });

test("prop: the build number alone decides whether TestFlight offers a newer build", () => {
  fc.assert(
    fc.property(version, build, version, build, (candidateVersion, candidateBuild, installedVersion, installedBuild) => {
      const candidate = { version: candidateVersion, buildNumber: candidateBuild, appId: "1" };
      const installed = { version: installedVersion, buildNumber: installedBuild };
      expect(isNewerTestFlightBuild(candidate, installed)).toBe(candidateBuild > installedBuild);
    }),
  );
});
