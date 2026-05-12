package menu

// Scheme indices (mirror dmenu's enum).
const (
	SchemeNorm = 0
	SchemeSel  = 1
	SchemeOut  = 2

	ColFg = 0
	ColBg = 1
)

// Config holds dmenu's command-line configuration.
type Config struct {
	TopBar          bool // -b inverts
	Fast            bool // -f
	CaseInsensitive bool // -i
	Lines           int  // -l
	Monitor         int  // -m, -1 = auto
	Prompt          string
	Font            string  // -fn
	EmbedWindow     uint32  // -w
	Colors          [3][2]string
	WordDelimiters  string
}

// DefaultConfig returns the same defaults as dmenu's config.def.h.
func DefaultConfig() *Config {
	c := &Config{
		TopBar:         true,
		Monitor:        -1,
		Font:           "monospace:size=10",
		WordDelimiters: " ",
	}
	c.Colors[SchemeNorm] = [2]string{"#bbbbbb", "#222222"} // fg, bg
	c.Colors[SchemeSel] = [2]string{"#eeeeee", "#005577"}
	c.Colors[SchemeOut] = [2]string{"#000000", "#00ffff"}
	return c
}
