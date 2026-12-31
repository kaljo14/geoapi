package handler

import _ "embed"

// Only projected on a single ad's detail request. The offline audit runs
// this same expression against the frozen inventory.
//
//go:embed market_street_clue.sql
var marketStreetClue string
