// Package scraper exposes the same official bilingual settlement list used by the collectors.
package scraper

import _ "embed"

//go:embed sofia_oblast.txt
var SofiaOblast string
