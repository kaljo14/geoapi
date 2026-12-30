package handler

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const selectionExample = `"branch":true,"usableArea":"87,50",
 "plan":{"profile":"coffee","time":"07:45","budget":"1850","contribution":"5,25","days":"26",
 "overhead":"2500","volume":"35","lift":"3","capacity":"10","lowExtras":"0","highExtras":"90","includeEstimate":true},
 "field":{"fitout":"2027-01-08","opening":"2027-02-01",
 "counts":[{"lat":42.69,"lng":23.32,"date":"2026-01-02","time":"07:25","minutes":15,"passers":0,"weather":"dry","direction":"both","visibility":"clear","queue":"yes","event":"","note":""}],
 "approaches":[{"lat":42.69,"lng":23.32,"name":"Metro","fromLat":42.68,"fromLng":23.33,"walked":"","note":""}],
 "notices":[{"name":"Street works","from":"2027-01-28","to":"2027-02-03","mode":"walk","source":"Notice","checked":"2026-12-01"}]}`

func TestSiteSelectionInput(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	valid := func(extra string) bool {
		return testSiteChange(`"schema":1`, `"schema":1,`+extra).validAt(now)
	}
	require.True(t, valid(selectionExample))
	require.True(t, valid(`"branch":false,"usableArea":""`))
	for _, pair := range [][2]string{
		{`"branch":true`, `"branch":"yes"`}, {"87,50", "0"}, {"coffee", "other"}, {"07:45", "24:00"}, {"5,25", "0"},
		{`"26"`, `"32"`}, {`"lowExtras":"0"`, `"lowExtras":"91"`}, {"2027-02-01", "2026-12-01"},
		{"2026-01-02", "2027-01-02"}, {"2026-12-01", "2026-02-29"}, {"2027-02-03", "2026-02-03"},
		{`"passers":0`, `"passers":-1`}, {`"minutes":15`, `"minutes":0.5`}, {"23.33", "25.67"},
		{"both", "side"}, {"walk", "other"}, {"dry", "ice"}, {"Metro", " "}, {"Notice", strings.Repeat("😀", 151)},
		{`"checked"`, `"Checked"`}, {`"note":""`, `"note":"","bad":true`},
	} {
		require.False(t, valid(strings.Replace(selectionExample, pair[0], pair[1], 1)), pair[0])
	}
	for _, part := range []string{`"field":null`, `"branch":null`, `"plan":{}`, `"usableArea":[]`} {
		require.False(t, valid(part))
	}
}
