package menu

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alexisbchz/hypermenu/internal/drw"
	"github.com/alexisbchz/hypermenu/internal/fontcfg"
	"github.com/alexisbchz/hypermenu/internal/keysym"
	"github.com/alexisbchz/hypermenu/internal/xinerama"
	"github.com/alexisbchz/hypermenu/internal/xproto"
)

const maxText = 4096 // matches dmenu's BUFSIZ-ish ceiling

// ErrCancelled is returned by Run when the user dismisses the menu (Escape,
// Ctrl-[, or the window getting destroyed).
var ErrCancelled = errors.New("cancelled")

// Run executes the menu with cfg. It blocks until the user selects an item,
// presses Escape, or stdin/X closes.
func Run(cfg *Config) error {
	if cfg == nil {
		return errors.New("menu: nil config")
	}

	m := &menu{cfg: cfg}
	// Read stdin first unless -f and stdin is not a tty (matches dmenu's
	// readstdin/grabkeyboard ordering distinction).
	if cfg.Fast && !isTTY(os.Stdin) {
		// Defer reading until after grabbing keyboard.
		if err := m.connect(); err != nil {
			return err
		}
		m.items = readItems(os.Stdin)
	} else {
		m.items = readItems(os.Stdin)
		if err := m.connect(); err != nil {
			return err
		}
	}

	if err := m.setup(); err != nil {
		return err
	}
	if !cfg.Fast || isTTY(os.Stdin) {
		if err := m.grabKeyboard(); err != nil {
			return err
		}
	} else {
		if err := m.grabKeyboard(); err != nil {
			return err
		}
	}
	m.matchInput()
	m.draw()
	return m.eventLoop()
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return (st.Mode() & os.ModeCharDevice) != 0
}

// ----------------------------------------------------------------------------
// internal state
// ----------------------------------------------------------------------------

type menu struct {
	cfg *Config

	c        *xproto.Conn
	root     uint32
	parent   uint32
	win      uint32
	drw      *drw.Drw
	fonts    *drw.FontSet
	fontDB   *fontcfg.DB
	schemes  [3]*drw.Scheme
	keymap   *xproto.KeyboardMapping
	modmap   *xproto.ModifierMapping
	cmp      cmpFns
	embed    bool

	// Atoms.
	atomClip uint32
	atomUTF8 uint32

	// Geometry.
	mw, mh int
	bh     int
	lrpad  int
	inputw int
	promptw int

	// Input.
	text    []byte
	cursor  int

	// Items / matches.
	items    []*item
	matches  *item
	matchEnd *item
	curr     *item
	prev     *item
	next     *item
	sel      *item

	// Saved focus to restore on exit (not used; dmenu doesn't restore).
	startTime time.Time
}

// ----------------------------------------------------------------------------
// connect / setup
// ----------------------------------------------------------------------------

func (m *menu) connect() error {
	c, err := xproto.Dial("")
	if err != nil {
		return err
	}
	m.c = c
	m.root = c.Screen.Root
	m.parent = m.root
	if m.cfg.EmbedWindow != 0 {
		m.parent = m.cfg.EmbedWindow
		m.embed = true
	}
	m.startTime = time.Now()
	m.cmp = makeCmp(m.cfg.CaseInsensitive)
	m.text = make([]byte, 0, 256)

	// Atoms.
	if m.atomClip, err = c.InternAtom("CLIPBOARD", false); err != nil {
		return err
	}
	if m.atomUTF8, err = c.InternAtom("UTF8_STRING", false); err != nil {
		return err
	}

	// Keyboard.
	if m.keymap, err = c.GetKeyboardMapping(); err != nil {
		return err
	}
	if m.modmap, err = c.GetModifierMapping(); err != nil {
		return err
	}
	return nil
}

func (m *menu) setup() error {
	// Load fonts.
	pat := fontcfg.ParsePattern(m.cfg.Font)
	db, err := fontcfg.Load()
	if err != nil {
		return fmt.Errorf("font scan: %w", err)
	}
	m.fontDB = db
	info := db.Match(pat)
	if info == nil {
		return fmt.Errorf("no fonts could be loaded")
	}
	primary, err := drw.LoadFont(info, pat.Size, 96)
	if err != nil {
		return err
	}
	m.fonts = drw.NewFontSet(primary, db)
	m.bh = m.fonts.Height() + 2
	m.lrpad = m.fonts.Height()

	// Build colour schemes. Each colour name is resolved to an X11 pixel
	// via AllocColor on the default colormap; we keep the same RGBA for CPU
	// rendering.
	cmap := m.c.Screen.DefaultColormap
	for i := 0; i < 3; i++ {
		fg, err := drw.ParseColor(m.cfg.Colors[i][ColFg])
		if err != nil {
			return fmt.Errorf("scheme %d fg: %w", i, err)
		}
		bg, err := drw.ParseColor(m.cfg.Colors[i][ColBg])
		if err != nil {
			return fmt.Errorf("scheme %d bg: %w", i, err)
		}
		fgRep, err := m.c.AllocColor(cmap, uint16(fg.R)<<8, uint16(fg.G)<<8, uint16(fg.B)<<8)
		if err != nil {
			return err
		}
		bgRep, err := m.c.AllocColor(cmap, uint16(bg.R)<<8, uint16(bg.G)<<8, uint16(bg.B)<<8)
		if err != nil {
			return err
		}
		m.schemes[i] = &drw.Scheme{Fg: fg, Bg: bg, FgPixel: fgRep.Pixel, BgPixel: bgRep.Pixel}
	}

	// Compute geometry.
	lines := maxInt(m.cfg.Lines, 0)
	m.mh = (lines + 1) * m.bh

	var x, y, mw int
	if m.parent == m.root {
		// Try Xinerama.
		screens, err := xinerama.Query(m.c)
		if err == nil && len(screens) > 0 {
			ix := m.selectXineramaScreen(screens)
			s := screens[ix]
			x = int(s.XOrg)
			if m.cfg.TopBar {
				y = int(s.YOrg)
			} else {
				y = int(s.YOrg) + int(s.Height) - m.mh
			}
			mw = int(s.Width)
		} else {
			// Fall back to the root window dimensions.
			x = 0
			if m.cfg.TopBar {
				y = 0
			} else {
				y = int(m.c.Screen.HeightInPixels) - m.mh
			}
			mw = int(m.c.Screen.WidthInPixels)
		}
	} else {
		// Embedded — use parent geometry.
		geo, err := m.c.GetGeometry(m.parent)
		if err != nil {
			return fmt.Errorf("could not get embedding window attributes: %w", err)
		}
		x = 0
		if m.cfg.TopBar {
			y = 0
		} else {
			y = int(geo.Height) - m.mh
		}
		mw = int(geo.Width)
	}
	m.mw = mw

	if m.cfg.Prompt != "" {
		m.promptw = m.textW(m.cfg.Prompt) - m.lrpad/4
	}
	m.inputw = m.mw / 3

	// Build the drawing context.
	m.drw = drw.New(m.c, m.root, uint16(m.mw), uint16(m.mh), m.fontDB)
	m.drw.Fonts = m.fonts

	// Create the override-redirect menu window.
	m.win = m.c.NewID()
	err = m.c.CreateWindow(xproto.CreateWindowReq{
		WID:                 m.win,
		Parent:              m.root,
		Depth:               0, // CopyFromParent
		X:                   int16(x),
		Y:                   int16(y),
		Width:               uint16(m.mw),
		Height:              uint16(m.mh),
		BorderWidth:         0,
		Class:               0,
		Visual:              0,
		SetBackPixel:        true,
		BackPixel:           m.schemes[SchemeNorm].BgPixel,
		SetOverrideRedirect: true,
		OverrideRedirect:    true,
		SetEventMask:        true,
		EventMask: xproto.EventMaskExposure | xproto.EventMaskKeyPress |
			xproto.EventMaskVisibility | xproto.EventMaskStructureNotify |
			xproto.EventMaskFocusChange,
	})
	if err != nil {
		return err
	}
	m.c.SetClassHint(m.win, "hypermenu", "hypermenu")
	// WM_NAME for friendlier identification.
	m.c.ChangeProperty(xproto.PropReplace, m.win, xproto.AtomWmName, xproto.AtomString, 8, []byte("hypermenu"))

	m.c.MapWindow(m.win)
	m.c.RaiseWindow(m.win)

	if m.embed {
		// Mirror dmenu's setup(): reparent into the host window, subscribe to
		// focus + substructure events on the parent, subscribe to focus on
		// every sibling so we can detect focus stealing, and then ask for
		// input focus.
		m.c.ReparentWindow(m.win, m.parent, int16(x), int16(y))
		m.c.SelectInput(m.parent, xproto.EventMaskFocusChange|xproto.EventMaskSubstructureNotify)
		if tree, err := m.c.QueryTree(m.parent); err == nil {
			for _, child := range tree.Children {
				if child == m.win {
					break
				}
				m.c.SelectInput(child, xproto.EventMaskFocusChange)
			}
		}
		m.grabFocus()
	}

	return m.c.Sync()
}

// grabFocus retries XSetInputFocus until our window owns focus (matches
// dmenu's grabfocus). Used only in embed mode.
func (m *menu) grabFocus() error {
	for i := 0; i < 100; i++ {
		if f, err := m.c.GetInputFocus(); err == nil && f.Focus == m.win {
			return nil
		}
		m.c.SetInputFocus(m.win, xproto.RevertToParent, xproto.CurrentTime)
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("cannot grab focus")
}

// selectXineramaScreen mirrors dmenu's setup() logic: prefer -m, then the
// monitor with the most overlap with the focused top-level window, else the
// monitor containing the pointer.
func (m *menu) selectXineramaScreen(screens []xinerama.Screen) int {
	n := len(screens)
	if m.cfg.Monitor >= 0 && m.cfg.Monitor < n {
		return m.cfg.Monitor
	}
	// Find focused top-level window.
	focus, _ := m.c.GetInputFocus()
	if focus != nil && focus.Focus != 0 && focus.Focus != m.root && focus.Focus != 1 /* PointerRoot */ {
		w := focus.Focus
		for {
			tr, err := m.c.QueryTree(w)
			if err != nil || tr.Parent == m.root || tr.Parent == 0 {
				break
			}
			w = tr.Parent
		}
		if attrs, err := m.c.GetGeometry(w); err == nil {
			best := -1
			bestArea := 0
			for i, s := range screens {
				ax := maxInt(0, minInt(int(attrs.X)+int(attrs.Width), int(s.XOrg)+int(s.Width))-maxInt(int(attrs.X), int(s.XOrg)))
				ay := maxInt(0, minInt(int(attrs.Y)+int(attrs.Height), int(s.YOrg)+int(s.Height))-maxInt(int(attrs.Y), int(s.YOrg)))
				area := ax * ay
				if area > bestArea {
					best = i
					bestArea = area
				}
			}
			if best >= 0 {
				return best
			}
		}
	}
	// Fall back to pointer.
	if p, err := m.c.QueryPointer(m.root); err == nil {
		for i, s := range screens {
			if int(p.RootX) >= int(s.XOrg) && int(p.RootX) < int(s.XOrg)+int(s.Width) &&
				int(p.RootY) >= int(s.YOrg) && int(p.RootY) < int(s.YOrg)+int(s.Height) {
				return i
			}
		}
	}
	return 0
}

// grabKeyboard mirrors dmenu's retry loop.
func (m *menu) grabKeyboard() error {
	if m.embed {
		return nil
	}
	for i := 0; i < 1000; i++ {
		st, err := m.c.GrabKeyboard(m.root, true, xproto.GrabModeAsync, xproto.GrabModeAsync, xproto.CurrentTime)
		if err == nil && st == 0 {
			return nil
		}
		time.Sleep(time.Millisecond)
	}
	return errors.New("cannot grab keyboard")
}

// ----------------------------------------------------------------------------
// matching / paging
// ----------------------------------------------------------------------------

func (m *menu) matchInput() {
	head, tail := matchList(m.items, string(m.text), m.cmp)
	m.matches = head
	m.matchEnd = tail
	m.curr = head
	m.sel = head
	m.calcOffsets()
}

func (m *menu) textW(s string) int {
	return m.fonts.MeasureString(s) + m.lrpad
}

func (m *menu) textWClamp(s string, n int) int {
	w := m.fonts.MeasureString(s) + m.lrpad
	if w > n {
		return n
	}
	return w
}

func (m *menu) calcOffsets() {
	var n int
	if m.cfg.Lines > 0 {
		n = m.cfg.Lines * m.bh
	} else {
		n = m.mw - (m.promptw + m.inputw + m.textW("<") + m.textW(">"))
	}
	// next
	i := 0
	m.next = m.curr
	for m.next != nil {
		var step int
		if m.cfg.Lines > 0 {
			step = m.bh
		} else {
			step = m.textWClamp(m.next.text, n)
		}
		i += step
		if i > n {
			break
		}
		m.next = m.next.right
	}
	// prev
	i = 0
	m.prev = m.curr
	for m.prev != nil && m.prev.left != nil {
		var step int
		if m.cfg.Lines > 0 {
			step = m.bh
		} else {
			step = m.textWClamp(m.prev.left.text, n)
		}
		i += step
		if i > n {
			break
		}
		m.prev = m.prev.left
	}
}

// ----------------------------------------------------------------------------
// drawing
// ----------------------------------------------------------------------------

func (m *menu) draw() {
	m.drw.SetScheme(m.schemes[SchemeNorm])
	m.drw.Rect(0, 0, m.mw, m.mh, true, true)

	x, y := 0, 0
	if m.cfg.Prompt != "" {
		m.drw.SetScheme(m.schemes[SchemeSel])
		x = m.drw.Text(x, 0, m.promptw, m.bh, m.lrpad/2, m.cfg.Prompt, false)
	}
	// Input field.
	w := m.inputw
	if m.cfg.Lines > 0 || m.matches == nil {
		w = m.mw - x
	}
	m.drw.SetScheme(m.schemes[SchemeNorm])
	m.drw.Text(x, 0, w, m.bh, m.lrpad/2, string(m.text), false)

	// Cursor.
	curpos := m.drw.TextWidth(string(m.text[:m.cursor])) + m.lrpad/2 - 1
	if curpos < w {
		m.drw.SetScheme(m.schemes[SchemeNorm])
		m.drw.Rect(x+curpos, 2, 2, m.bh-4, true, false)
	}

	if m.cfg.Lines > 0 {
		// Vertical list.
		yy := y
		for it := m.curr; it != nil && it != m.next; it = it.right {
			yy += m.bh
			m.drawItem(it, x, yy, m.mw-x)
		}
	} else if m.matches != nil {
		// Horizontal list.
		x += m.inputw
		w := m.textW("<")
		if m.curr != nil && m.curr.left != nil {
			m.drw.SetScheme(m.schemes[SchemeNorm])
			m.drw.Text(x, 0, w, m.bh, m.lrpad/2, "<", false)
		}
		x += w
		for it := m.curr; it != nil && it != m.next; it = it.right {
			x = m.drawItem(it, x, 0, m.textWClamp(it.text, m.mw-x-m.textW(">")))
		}
		if m.next != nil {
			w := m.textW(">")
			m.drw.SetScheme(m.schemes[SchemeNorm])
			m.drw.Text(m.mw-w, 0, w, m.bh, m.lrpad/2, ">", false)
		}
	}
	m.drw.Map(m.win, 0, 0, m.mw, m.mh)
}

func (m *menu) drawItem(it *item, x, y, w int) int {
	switch {
	case it == m.sel:
		m.drw.SetScheme(m.schemes[SchemeSel])
	case it.out:
		m.drw.SetScheme(m.schemes[SchemeOut])
	default:
		m.drw.SetScheme(m.schemes[SchemeNorm])
	}
	return m.drw.Text(x, y, w, m.bh, m.lrpad/2, it.text, false)
}

// ----------------------------------------------------------------------------
// text editing helpers
// ----------------------------------------------------------------------------

// nextrune finds the next valid UTF-8 boundary from cursor in direction inc
// (+1 or -1). Mirrors dmenu's nextrune().
func (m *menu) nextRune(inc int) int {
	n := m.cursor + inc
	for n+inc >= 0 && n >= 0 && n < len(m.text) && (m.text[n]&0xc0) == 0x80 {
		n += inc
	}
	if n < 0 {
		return 0
	}
	if n > len(m.text) {
		return len(m.text)
	}
	return n
}

// insert inserts str (or deletes if n<0) at the cursor. n is the byte length.
func (m *menu) insert(str []byte, n int) {
	if len(m.text)+n > maxText-1 {
		return
	}
	if n > 0 {
		// Make room.
		m.text = append(m.text, str[:n]...) // grow
		copy(m.text[m.cursor+n:], m.text[m.cursor:len(m.text)-n])
		copy(m.text[m.cursor:m.cursor+n], str[:n])
	} else if n < 0 {
		// Delete -n bytes starting at cursor+n.
		from := m.cursor + n
		if from < 0 {
			from = 0
		}
		copy(m.text[from:], m.text[m.cursor:])
		m.text = m.text[:len(m.text)+n]
	}
	m.cursor += n
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.cursor > len(m.text) {
		m.cursor = len(m.text)
	}
	m.matchInput()
}

// moveWordEdge moves the cursor to a word boundary per dmenu's worddelimiters.
func (m *menu) moveWordEdge(dir int) {
	delims := m.cfg.WordDelimiters
	isDelim := func(off int) bool {
		if off < 0 || off >= len(m.text) {
			return true
		}
		return strings.IndexByte(delims, m.text[off]) >= 0
	}
	if dir < 0 {
		for m.cursor > 0 && isDelim(m.nextRune(-1)) {
			m.cursor = m.nextRune(-1)
		}
		for m.cursor > 0 && !isDelim(m.nextRune(-1)) {
			m.cursor = m.nextRune(-1)
		}
	} else {
		for m.cursor < len(m.text) && isDelim(m.cursor) {
			m.cursor = m.nextRune(+1)
		}
		for m.cursor < len(m.text) && !isDelim(m.cursor) {
			m.cursor = m.nextRune(+1)
		}
	}
}

// ----------------------------------------------------------------------------
// event loop
// ----------------------------------------------------------------------------

func (m *menu) eventLoop() error {
	defer m.cleanup()
	for {
		select {
		case ev, ok := <-m.c.Events():
			if !ok {
				return errors.New("server connection closed")
			}
			if exit, err := m.handleEvent(ev); err != nil {
				return err
			} else if exit {
				return nil
			}
		case err := <-m.c.Errs():
			return err
		}
	}
}

// cleanup releases the keyboard grab and syncs so the server has fully
// processed everything before the process exits.
func (m *menu) cleanup() {
	if m.c == nil {
		return
	}
	if !m.embed {
		m.c.UngrabKeyboard(xproto.CurrentTime)
	}
	_ = m.c.Sync()
	m.c.Close()
}

func (m *menu) handleEvent(ev xproto.Event) (exit bool, err error) {
	switch e := ev.(type) {
	case xproto.KeyPressEvent:
		return m.handleKey(e)
	case xproto.ExposeEvent:
		if e.Count == 0 {
			m.drw.Map(m.win, 0, 0, m.mw, m.mh)
		}
	case xproto.VisibilityNotifyEvent:
		// state 0=Unobscured, 1=PartiallyObscured, 2=FullyObscured.
		if e.State != 0 {
			m.c.RaiseWindow(m.win)
		}
	case xproto.FocusInEvent:
		// In embed mode, dmenu reasserts focus whenever another window
		// inside the host steals it. Non-embed mode has the keyboard
		// grabbed outright, so focus changes are harmless and we ignore
		// them to avoid tight-looping on legitimate FocusIn deliveries.
		if m.embed && e.Window != m.win {
			m.grabFocus()
		}
	case xproto.SelectionNotifyEvent:
		if e.Property == m.atomUTF8 {
			m.paste()
		}
	case xproto.DestroyNotifyEvent:
		if e.Window == m.win {
			return false, ErrCancelled
		}
	case xproto.MappingNotifyEvent:
		// Refresh keyboard map.
		if km, kerr := m.c.GetKeyboardMapping(); kerr == nil {
			m.keymap = km
		}
	}
	return false, nil
}


// ----------------------------------------------------------------------------
// key handling
// ----------------------------------------------------------------------------

func (m *menu) handleKey(ev xproto.KeyPressEvent) (exit bool, err error) {
	ks := m.keymap.Lookup(ev.Detail, ev.State)
	// Fold keypad arrows.
	if eq, isKP := keysym.IsKeypadEquivalent(ks); isKP {
		ks = eq
	}
	state := ev.State

	if state&keysym.ControlMask != 0 {
		switch ks {
		case 'a':
			ks = keysym.KHome
		case 'b':
			ks = keysym.KLeft
		case 'c', 'g':
			ks = keysym.KEscape
		case 'd':
			ks = keysym.KDelete
		case 'e':
			ks = keysym.KEnd
		case 'f':
			ks = keysym.KRight
		case 'h':
			ks = keysym.KBackSpace
		case 'i':
			ks = keysym.KTab
		case 'j', 'J', 'm', 'M':
			ks = keysym.KReturn
			state &^= keysym.ControlMask
		case 'n':
			ks = keysym.KDown
		case 'p':
			ks = keysym.KUp
		case 'k': // delete right
			m.text = m.text[:m.cursor]
			m.matchInput()
			m.draw()
			return false, nil
		case 'u':
			m.insert(nil, -m.cursor)
			m.draw()
			return false, nil
		case 'w': // delete word left
			for m.cursor > 0 && strings.IndexByte(m.cfg.WordDelimiters, m.text[m.nextRune(-1)]) >= 0 {
				m.insert(nil, m.nextRune(-1)-m.cursor)
			}
			for m.cursor > 0 && strings.IndexByte(m.cfg.WordDelimiters, m.text[m.nextRune(-1)]) < 0 {
				m.insert(nil, m.nextRune(-1)-m.cursor)
			}
			m.draw()
			return false, nil
		case 'y', 'Y':
			sel := uint32(xproto.AtomPrimary)
			if state&keysym.ShiftMask != 0 {
				sel = m.atomClip
			}
			m.c.ConvertSelection(m.win, sel, m.atomUTF8, m.atomUTF8, xproto.CurrentTime)
			return false, nil
		case keysym.KLeft:
			m.moveWordEdge(-1)
			m.draw()
			return false, nil
		case keysym.KRight:
			m.moveWordEdge(+1)
			m.draw()
			return false, nil
		case keysym.KReturn:
			// ctrl-return without other flags = continue after print (handled below)
		case keysym.KBracketLeft:
			return false, ErrCancelled
		default:
			return false, nil
		}
	} else if state&keysym.Mod1Mask != 0 {
		switch ks {
		case 'b':
			m.moveWordEdge(-1)
			m.draw()
			return false, nil
		case 'f':
			m.moveWordEdge(+1)
			m.draw()
			return false, nil
		case 'g':
			ks = keysym.KHome
		case 'G':
			ks = keysym.KEnd
		case 'h':
			ks = keysym.KUp
		case 'j':
			ks = keysym.KNext
		case 'k':
			ks = keysym.KPrior
		case 'l':
			ks = keysym.KDown
		default:
			return false, nil
		}
	}

	switch ks {
	case keysym.KEscape:
		return false, ErrCancelled
	case keysym.KReturn:
		var out string
		if m.sel != nil && state&keysym.ShiftMask == 0 {
			out = m.sel.text
		} else {
			out = string(m.text)
		}
		fmt.Println(out)
		if state&keysym.ControlMask == 0 {
			return true, nil
		}
		if m.sel != nil {
			m.sel.out = true
		}
	case keysym.KBackSpace:
		if m.cursor == 0 {
			return false, nil
		}
		m.insert(nil, m.nextRune(-1)-m.cursor)
	case keysym.KDelete:
		if m.cursor >= len(m.text) {
			return false, nil
		}
		m.cursor = m.nextRune(+1)
		m.insert(nil, m.nextRune(-1)-m.cursor)
	case keysym.KHome:
		if m.sel == m.matches {
			m.cursor = 0
		} else {
			m.sel = m.matches
			m.curr = m.matches
			m.calcOffsets()
		}
	case keysym.KEnd:
		if m.cursor < len(m.text) {
			m.cursor = len(m.text)
		} else if m.next != nil {
			m.curr = m.matchEnd
			m.calcOffsets()
			m.curr = m.prev
			m.calcOffsets()
			for m.next != nil && m.curr != nil && m.curr.right != nil {
				m.curr = m.curr.right
				m.calcOffsets()
			}
			m.sel = m.matchEnd
		}
	case keysym.KLeft:
		if m.cursor > 0 && (m.sel == nil || m.sel.left == nil || m.cfg.Lines > 0) {
			m.cursor = m.nextRune(-1)
			break
		}
		if m.cfg.Lines > 0 {
			return false, nil
		}
		fallthroughUp(m)
	case keysym.KUp:
		fallthroughUp(m)
	case keysym.KRight:
		if m.cursor < len(m.text) {
			m.cursor = m.nextRune(+1)
			break
		}
		if m.cfg.Lines > 0 {
			return false, nil
		}
		fallthroughDown(m)
	case keysym.KDown:
		fallthroughDown(m)
	case keysym.KPrior:
		if m.prev == nil {
			return false, nil
		}
		m.sel = m.prev
		m.curr = m.prev
		m.calcOffsets()
	case keysym.KNext:
		if m.next == nil {
			return false, nil
		}
		m.sel = m.next
		m.curr = m.next
		m.calcOffsets()
	case keysym.KTab:
		if m.sel == nil {
			return false, nil
		}
		s := m.sel.text
		if len(s) > maxText-1 {
			s = s[:maxText-1]
		}
		m.text = append(m.text[:0], []byte(s)...)
		m.cursor = len(m.text)
		m.matchInput()
	default:
		if r := keysym.ToRune(ks); r != 0 {
			var buf [utf8.UTFMax]byte
			n := utf8.EncodeRune(buf[:], r)
			// Skip ASCII control characters (matches dmenu's iscntrl filter).
			if r < 0x20 && r != 0x09 /* Tab is handled above */ {
				return false, nil
			}
			m.insert(buf[:n], n)
		}
	}
	m.draw()
	return false, nil
}

func fallthroughUp(m *menu) {
	if m.sel != nil && m.sel.left != nil {
		m.sel = m.sel.left
		if m.sel.right == m.curr {
			m.curr = m.prev
			m.calcOffsets()
		}
	}
}

func fallthroughDown(m *menu) {
	if m.sel != nil && m.sel.right != nil {
		m.sel = m.sel.right
		if m.sel == m.next {
			m.curr = m.next
			m.calcOffsets()
		}
	}
}

// ----------------------------------------------------------------------------
// paste handling
// ----------------------------------------------------------------------------

func (m *menu) paste() {
	prop, err := m.c.GetProperty(false, m.win, m.atomUTF8, m.atomUTF8, 0, maxText/4+1)
	if err != nil || prop == nil || len(prop.Value) == 0 {
		return
	}
	data := prop.Value
	// Stop at first newline (dmenu behaviour).
	if i := strings.IndexByte(string(data), '\n'); i >= 0 {
		data = data[:i]
	}
	m.insert(data, len(data))
	m.draw()
}

// ----------------------------------------------------------------------------
// misc helpers
// ----------------------------------------------------------------------------

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
