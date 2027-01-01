// Package hivellama holds the license texts that ship inside the program. It is at the
// root because Go embeds only files at or below the package's folder.
package hivellama

import _ "embed"

//go:embed LICENSE
var license string

//go:embed THIRD_PARTY_NOTICES.md
var notices string

// Licenses is LICENSE followed by THIRD_PARTY_NOTICES.md.
var Licenses = license + "\n" + notices
