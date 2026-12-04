package verdict

// RoomRow is a row of the table of "Still caught, with little room now"
// (--compare --room) cell by cell, as the text writes them with every value:
// for a page to lay out as it likes, and to keep with what a person
// approves. Before is "–" where the rule had no room before, and "not worked
// out" where the side before was cut.
type RoomRow struct {
	Incident string   `json:"incident"`
	Rule     string   `json:"rule"`
	Before   string   `json:"before"`
	Now      string   `json:"now"`
	Also     []string `json:"also,omitempty"`
}

// RoomRows are the rows of the comparison's table of rooms, set by SetRooms,
// each cell written as the text writes it: the same rows, a row for each part
// of a room that is little now and wasn't before. A rule's room that wasn't
// worked out from the history says what the rule says (RoomsFromRuleOnly).
func (c *Comparison) RoomRows() []RoomRow {
	var also [][]string
	cells := c.roomRowCells(func(s string) string { return Clean(s) },
		func(o []string) string {
			also = append(also, o)
			return ""
		}, func(r CompareRoom) string { return Clean(r.Incident) })
	rows := make([]RoomRow, 0, len(cells))
	for i, x := range cells {
		row := RoomRow{Incident: x[0], Rule: x[1], Before: x[2], Now: x[3]}
		for _, n := range also[i] {
			row.Also = append(row.Also, Clean(n))
		}
		rows = append(rows, row)
	}
	return rows
}
