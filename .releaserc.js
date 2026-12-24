/** @type {import('semantic-release').GlobalConfig} */
module.exports = {
  branches: ["main"],
  plugins: [
    [
      "@semantic-release/commit-analyzer",
      {
        preset: "conventionalcommits",
        releaseRules: [
          { breaking: true, release: "major" },
          { type: "feat", release: "minor" },
          { type: "fix", release: "patch" },
          { type: "perf", release: "patch" },
          { type: "revert", release: "patch" },
          // chore, docs, style, refactor, test, build, ci → no release
        ],
      },
    ],
    [
      "@semantic-release/release-notes-generator",
      {
        preset: "conventionalcommits",
        presetConfig: {
          types: [
            { type: "feat", section: "Features" },
            { type: "fix", section: "Bug Fixes" },
            { type: "perf", section: "Performance Improvements" },
            { type: "revert", section: "Reverts" },
            { type: "docs", section: "Documentation", effect: "changelog" },
            { type: "chore", effect: "hidden" },
            { type: "style", effect: "hidden" },
            { type: "refactor", effect: "hidden" },
            { type: "test", effect: "hidden" },
            { type: "build", effect: "hidden" },
            { type: "ci", effect: "hidden" },
          ],
        },
      },
    ],
    "@semantic-release/github",
  ],
};
