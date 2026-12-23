package flights

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalog_HasThreeFlightsWith60SeatsEach(t *testing.T) {
	all := All()
	require.Len(t, all, 3)
	for _, f := range all {
		assert.Len(t, SeatIDs(f), 60, "flight %s", f.ID)
		assert.Equal(t, []string{"C"}, f.AisleAfter, "flight %s", f.ID)
		assert.False(t, f.DepartureTime.IsZero(), "flight %s", f.ID)
	}
}

func TestAll_ReturnsACopy(t *testing.T) {
	first := All()
	first[0].ID = "CHANGED"
	assert.NotEqual(t, "CHANGED", All()[0].ID)
}

func TestGet(t *testing.T) {
	f, ok := Get("FB101")
	require.True(t, ok)
	assert.Equal(t, "TLV", f.From)
	assert.Equal(t, "LHR", f.To)

	_, ok = Get("NOPE")
	assert.False(t, ok)
}

func TestSeatIDs_Order(t *testing.T) {
	f, _ := Get("FB101")
	ids := SeatIDs(f)
	assert.Equal(t, []string{"1A", "1B", "1C", "1D", "1E", "1F", "2A"}, ids[:7])
	assert.Equal(t, "10F", ids[len(ids)-1])
}

func TestParseSeatID(t *testing.T) {
	f, _ := Get("FB101")

	row, letter, ok := ParseSeatID(f, "10F")
	require.True(t, ok)
	assert.Equal(t, 10, row)
	assert.Equal(t, "F", letter)

	for _, valid := range []string{"1A", "3C", "10A"} {
		assert.True(t, IsValidSeat(f, valid), valid)
	}
	for _, invalid := range []string{"", "A", "0A", "11A", "3Z", "C3", "03A", "+3A", "3a", "3CC", " 3C"} {
		assert.False(t, IsValidSeat(f, invalid), "%q should be invalid", invalid)
	}
}

func TestParse_RejectsBadCatalogs(t *testing.T) {
	cases := map[string]string{
		"not json":      `{`,
		"empty":         `[]`,
		"no id":         `[{"rows":1,"seatLetters":["A"]}]`,
		"duplicate id":  `[{"id":"X","rows":1,"seatLetters":["A"]},{"id":"X","rows":1,"seatLetters":["A"]}]`,
		"zero rows":     `[{"id":"X","rows":0,"seatLetters":["A"]}]`,
		"no seat lettr": `[{"id":"X","rows":1,"seatLetters":[]}]`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parse([]byte(data))
			assert.Error(t, err)
		})
	}
}

// The JSON field names are part of the REST contract (frontend/src/api/types.ts).
func TestFlight_JSONFieldNames(t *testing.T) {
	f, _ := Get("FB101")
	b, err := json.Marshal(f)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	for _, key := range []string{"id", "from", "to", "departureTime", "aircraft", "rows", "seatLetters", "aisleAfter"} {
		assert.Contains(t, m, key)
	}
}
