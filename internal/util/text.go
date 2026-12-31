package util

// TextMatch is a part of a text. Start and End are byte offsets.
type TextMatch struct {
	Text  string
	Start int
	End   int
}
