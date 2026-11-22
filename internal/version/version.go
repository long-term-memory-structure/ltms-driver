// Package version is the release this tree is: one constant, read by the daemon's banner and served to the web UI
// in GET /api/status, so the two cannot name different releases.
package version

// Version is this release's number. The banner and the web UI said "go-driver 0.2", each typed apart, after the
// tree had become 1.0.0.
const Version = "1.0.0"
