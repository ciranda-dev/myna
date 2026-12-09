// SPDX-License-Identifier: AGPL-3.0-only

//go:build !production

package app

// releaseBuild is false in development builds (wails3 dev, go test), which never replace themselves.
const releaseBuild = false
