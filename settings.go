package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/rex"
)

// Settings are the user's choices, in two layers: the Defaults of this PC,
// in defaults.json beside the local server's state, and the overrides of
// each host, kept with that host's server as its "settings" document, so
// that a host looks the same from any PC. A field's kind, in its tag, says
// how the layers combine:
//
//   - look: the host's value when set, else the Defaults'. Appearance, fonts.
//   - host: the host's value only; the host's own default when unset. The
//     shell, scrollback: nothing of this PC's applies to another machine.
//   - pc: the Defaults' value only, never sent to a host. Notifications,
//     reconnecting.
//
// Unset is the zero value: "" for strings, 0 for numbers, nil for *bool.
// The sections are the pages of the settings dialogue, in that order.
type Settings struct {
	V          int        `json:"v,omitempty"`
	Appearance Appearance `json:"appearance,omitzero"`
	Terminal   Terminal   `json:"terminal,omitzero"`
	OMP        OMP        `json:"omp,omitzero"`
	Browser    Browser    `json:"browser,omitzero"`
	Editor     Editor     `json:"editor,omitzero"`
	Shell      Shell      `json:"shell,omitzero"`
	General    General    `json:"general,omitzero"`
	Hosts      Hosts      `json:"hosts,omitzero"`
}

// settingsVersion is the document's version: for migrating a field whose
// meaning changed, on read. 2 moved the Tern Surface Protocol switch from
// terminal.tsp, the host's only, to omp.tsp; 3 made the transparent
// terminal background switch an opacity, appearance.backgroundOpacity; 4
// turned the Tern Surface Protocol on by default, over a switch saved off
// before then.
const settingsVersion = 4

type Appearance struct {
	// Mode is "light", "dark", or "" to follow the system.
	Mode string `json:"mode,omitempty" kind:"look" label:"Appearance" group:"Window"`
	// Theme and ThemeLight name the terminal's colors, in dark and light
	// windows, among Ghostty's themes; "GoRex" is the app's own.
	Theme      string `json:"theme,omitempty" kind:"look" label:"Colors in dark windows" group:"Terminal colors"`
	ThemeLight string `json:"themeLight,omitempty" kind:"look" label:"Colors in light windows" group:"Terminal colors"`
	// Tint is the window's background: "gorex" for the app's own
	// gradients, "none" for neutral grays, or custom colors mixed into
	// the gradient, "#rrggbb" or "#top,#bottom".
	Tint string `json:"tint,omitempty" kind:"look" label:"Tint" group:"Window"`
	// WindowTitle is "host", "hostAndTab" or "tab": what the window's
	// title names.
	WindowTitle string `json:"windowTitle,omitempty" kind:"pc" label:"Window title" group:"Window"`
	// WindowMaterial is the translucent, blurred material behind the
	// window, by MyGo's names ("mica", "acrylic", "tabbed" on Windows;
	// "sidebar", "hud" and the like on macOS), or "" for none. On Windows
	// a window is made with its material: a change shows at the next start.
	WindowMaterial string `json:"windowMaterial,omitempty" kind:"pc" label:"Window material" group:"Window" os:"windows,darwin"`
	// Name is shown for the host instead of its own name.
	Name string `json:"name,omitempty" kind:"look" label:"Host name" group:"Window"`
	// BackgroundOpacity is how much of the terminal colors' background
	// shows, in per cent, over the window's (MyGo's
	// terminal.Options.BackgroundOpacity): nil for unset, as 0 is a value.
	BackgroundOpacity *int `json:"backgroundOpacity,omitempty" kind:"look" label:"Terminal background opacity" group:"Window" note:"How much of the terminal colors' own background shows. Lower values let the window's Tint show through."`
	// ScrollbarWidth is how wide scroll bars are, in DIPs, through MyGo's
	// theme: the terminal's, and those of what scrolls in the window
	// (surfaces, editors, settings, lists), one bar for all;
	// ScrollbarMinLength how long their handles are at least, as a long
	// scrollback's would be a sliver; ScrollbarsAlways shows them
	// whenever what they scroll overflows, rather than only while the
	// pointer is over it.
	ScrollbarWidth     float32 `json:"scrollbarWidth,omitempty" kind:"pc" label:"Scroll bar width" group:"Scroll bars"`
	ScrollbarMinLength float32 `json:"scrollbarMinLength,omitempty" kind:"pc" label:"Minimum scroll handle length" group:"Scroll bars"`
	ScrollbarsAlways   *bool   `json:"scrollbarsAlways,omitempty" kind:"pc" label:"Always show scroll bars" group:"Scroll bars"`
	// ScrollSpeed is how far the wheel and a touchpad scroll terminal
	// panes, in per cent of the system's own speed (MyGo's
	// terminal.Options.ScrollMultiplier); SmoothScroll glides a wheel's
	// notch there rather than jumping (terminal.Options.SmoothScroll).
	ScrollSpeed  int   `json:"scrollSpeed,omitempty" kind:"pc" label:"Scroll speed" group:"Scrolling" note:"How far the mouse wheel and touchpad scroll terminal panes, in per cent of the system's speed"`
	SmoothScroll *bool `json:"smoothScroll,omitempty" kind:"pc" label:"Smooth scrolling" group:"Scrolling" note:"The mouse wheel glides terminal panes to where it scrolls them. Off, they jump by whole rows. Touchpads always follow the fingers, and it is off when the system asks for less motion."`
}

type Terminal struct {
	Font       string  `json:"font,omitempty" kind:"look" label:"Font" group:"Text"`
	Size       float32 `json:"size,omitempty" kind:"look" label:"Size" group:"Text"`
	Weight     int     `json:"weight,omitempty" kind:"look" label:"Weight" group:"Text"`
	LineHeight float32 `json:"lineHeight,omitempty" kind:"look" label:"Line height" group:"Text"`
	Ligatures  *bool   `json:"ligatures,omitempty" kind:"look" label:"Ligatures" group:"Text"`
	Thicken    *bool   `json:"thicken,omitempty" kind:"look" label:"Thicker text" os:"darwin" group:"Text"`
	// Cursor is "block", "bar" or "underline".
	Cursor string `json:"cursor,omitempty" kind:"look" label:"Cursor" group:"Cursor"`
	Blink  *bool  `json:"blink,omitempty" kind:"look" label:"Cursor blinks" group:"Cursor"`
	// Trail has the cursor leave a fading trail as it jumps (MyGo's
	// terminal.Options.CursorTrail).
	Trail *bool `json:"trail,omitempty" kind:"look" label:"Cursor trail" group:"Cursor" note:"The cursor leaves a short trail as it jumps to another line or across a line, so the eye finds where it went."`
	// Scrollback is in lines, for the session's buffer on the server and
	// the window's: as many at any width (a line of a wider terminal
	// takes more memory, some 8 bytes a column).
	Scrollback int `json:"scrollback,omitempty" kind:"host" label:"Scrollback lines" group:"Buffer"`
	// Images is the memory, in MB, for the images programs show with the
	// Kitty graphics protocol, in the session's buffer on the server and
	// in the window's; -1 for none, which refuses them.
	Images int `json:"images,omitempty" kind:"host" label:"Image memory" group:"Buffer"`
	// CompressScrollback has this PC's windows compress their copy of
	// the scrollback while idle; a host's server always compresses its
	// own (MyGo's terminal.Options.NoCompression).
	CompressScrollback *bool `json:"compressScrollback,omitempty" kind:"pc" label:"Compress scrollback" group:"Buffer" note:"Compresses this PC's copy of the scrollback while idle, to use less memory. Hosts always compress theirs."`
	CopyOnSelect       *bool `json:"copyOnSelect,omitempty" kind:"pc" label:"Copy on select" group:"Input and bell"`
	// The copy and paste keys beside Ctrl+Shift+C and +V (⌘C and ⌘V on
	// macOS): Windows' habits, on by default there.
	CtrlCCopies      *bool `json:"ctrlCCopies,omitempty" kind:"pc" label:"Ctrl+C copies the selection (interrupts when none)" os:"windows,linux" group:"Copy and paste"`
	CtrlVPastes      *bool `json:"ctrlVPastes,omitempty" kind:"pc" label:"Ctrl+V pastes" os:"windows,linux" group:"Copy and paste"`
	InsertKeys       *bool `json:"insertKeys,omitempty" kind:"pc" label:"Ctrl+Insert copies, Shift+Insert pastes" os:"windows,linux" group:"Copy and paste"`
	RightClickPastes *bool `json:"rightClickPastes,omitempty" kind:"pc" label:"Right click pastes (copies the selection when there is one)" group:"Copy and paste"`
	OptionAsAlt      *bool `json:"optionAsAlt,omitempty" kind:"pc" label:"Option as Alt" os:"darwin" group:"Input and bell"`
	// Bell is "none", "mark" (the pane asks for attention) or "sound".
	Bell string `json:"bell,omitempty" kind:"pc" label:"Bell" group:"Input and bell"`
	// Identity is the terminal programs are told they run in, by
	// TERM_PROGRAM: "ghostty", whose terminal GoRex's is, so that they use
	// what it draws (links, notifications, images), or "gorex".
	Identity string `json:"identity,omitempty" kind:"look" label:"Programs see it as" group:"Identity"`
	// StatusNotify notifies when a program says it waits on the user, has
	// finished or failed (OSC 7501), out of sight.
	StatusNotify *bool `json:"statusNotify,omitempty" kind:"look" label:"Notify when a program needs you, finishes or fails" group:"Program status"`
}

// OMP is how programs that speak the Tern Surface Protocol, omp the one
// known, are drawn: their surfaces' text, code, layout and motion.
type OMP struct {
	// TSP has the host's sessions answer programs that speak the Tern
	// Surface Protocol, whose surfaces the window then draws over the
	// terminal, in sessions started after a change; on by default (see
	// TSP.md).
	TSP *bool `json:"tsp,omitempty" kind:"look" label:"Tern Surface Protocol" group:"Protocol"`
	// Font and Size are the surfaces' text, the system's UI font when the
	// font is unset; the interface's other sizes keep their ratios to
	// Size. MessageSize is the messages' (Markdown, thinking among them)
	// and the composer's, which follows Size when unset (tspMessageSize).
	// LineHeight is the messages'.
	Font        string  `json:"font,omitempty" kind:"look" label:"Font" group:"Text"`
	MessageSize float32 `json:"messageSize,omitempty" kind:"look" label:"Message size" group:"Text" note:"Messages, thinking and the composer"`
	Size        float32 `json:"size,omitempty" kind:"look" label:"Interface size" group:"Text" note:"Tool cards, labels, pickers and omp's /settings"`
	LineHeight  float32 `json:"lineHeight,omitempty" kind:"look" label:"Line height" group:"Text" note:"Messages and thinking"`
	// CodeFont, CodeSize and CodeLigatures are the code's (commands and
	// their output, diffs, code blocks, paths): the terminal's when unset.
	CodeFont      string  `json:"codeFont,omitempty" kind:"look" label:"Font" group:"Code text"`
	CodeSize      float32 `json:"codeSize,omitempty" kind:"look" label:"Size" group:"Code text"`
	CodeLigatures *bool   `json:"codeLigatures,omitempty" kind:"look" label:"Ligatures" group:"Code text"`
	// DockWidth is the composer's width at most, in DIPs; MessageWidth the
	// transcript's, -1 for none (unset is the builtin's, none).
	DockWidth    float32 `json:"dockWidth,omitempty" kind:"look" label:"Maximum composer width" group:"Layout"`
	MessageWidth float32 `json:"messageWidth,omitempty" kind:"look" label:"Maximum message width" group:"Layout"`
	// Spacing is "compact", "normal" or "roomy": the room between blocks
	// and in cards.
	Spacing string `json:"spacing,omitempty" kind:"look" label:"Spacing" group:"Layout"`
	// FoldWork folds the agent's work in a transcript as Tern does: its
	// tool calls and thoughts as the lines of a run under one head.
	FoldWork *bool `json:"foldWork,omitempty" kind:"look" label:"Fold work" group:"Transcript" note:"Tool calls and thoughts as one line each, under \"Worked for\""`
	// FoldThinking folds a thought's steps once the agent moves on, as
	// Tern's Fold thinking does; ThoughtLines is how many lines a folded
	// step shows, 1 to 5.
	FoldThinking *bool `json:"foldThinking,omitempty" kind:"look" label:"Fold thinking" group:"Transcript" note:"Thoughts fold to their first lines once the agent moves on"`
	ThoughtLines int   `json:"thoughtLines,omitempty" kind:"look" label:"Thought lines" group:"Transcript" note:"How many lines a folded thought step shows, 1 to 5"`
	// RunningColor is the color of running work: a running tool call's
	// tint, icon and line (runningColors).
	RunningColor string `json:"runningColor,omitempty" kind:"look" label:"Running color" group:"Transcript" note:"Tool calls while they run"`
	// Motion animates the working indicators: the label's shimmer, the
	// star, the context meter's sweep.
	Motion *bool `json:"motion,omitempty" kind:"pc" label:"Animate working indicators" group:"Motion"`
	// FileClick and FileCtrlClick are what a click on a file's name in a
	// tool card, or on a file named in a message, does, and one with
	// Ctrl (⌘ on macOS): "popup" shows it over the pane, "tab" in an
	// editor tab, "none" nothing. FileLinks makes the files messages name
	// (as `FOO.md`) links, when they are files in the session's folder.
	FileClick     string `json:"fileClick,omitempty" kind:"pc" label:"Click on a file" group:"Files"`
	FileCtrlClick string `json:"fileCtrlClick,omitempty" kind:"pc" label:"Ctrl+click on a file" group:"Files"`
	FileLinks     *bool  `json:"fileLinks,omitempty" kind:"pc" label:"Make file names in messages links" group:"Files"`
}

type Shell struct {
	// Command is the program of new sessions, "" for the user's shell, and
	// Args its arguments, as on a command line.
	Command string `json:"command,omitempty" kind:"host" label:"Command" group:"Shell"`
	Args    string `json:"args,omitempty" kind:"host" label:"Arguments" group:"Shell"`
	Login   *bool  `json:"login,omitempty" kind:"host" label:"Login shell" group:"Shell"`
	// StartIn is "current" (the focused pane's directory) or "home".
	StartIn string `json:"startIn,omitempty" kind:"host" label:"New tabs start in" group:"Shell"`
	// Env adds to the environment of new sessions, one KEY=value per line.
	Env string `json:"env,omitempty" kind:"host" label:"Environment" group:"Shell"`
	// Resume is what happens to the programs that asked to be resumed
	// (OSC 7577) when the host's session server restarted: "ask",
	// "always" or "never"; ResumeAlways names the programs resumed
	// without asking, separated by commas or spaces.
	Resume       string `json:"resume,omitempty" kind:"host" label:"Resume programs after the server restarts" group:"Shell"`
	ResumeAlways string `json:"resumeAlways,omitempty" kind:"host" label:"Resume without asking" group:"Shell"`
}

type General struct {
	ConfirmClose         *bool `json:"confirmClose,omitempty" kind:"pc" label:"Confirm closing a pane running a program" group:"Panes" os:"windows,darwin,linux"`
	ConfirmCloseSessions *bool `json:"confirmCloseSessions,omitempty" kind:"pc" label:"Confirm closing terminal panes and tabs" group:"Panes" os:"android" note:"Ask before ending a terminal session, even when the shell is idle."`
	// Notifications turns the desktop's notifications on: those of long
	// commands (Notify), of programs' status (Terminal.StatusNotify) and
	// those programs send (OSC 9, 777). Off, none shows, and on Windows
	// no notification area icon comes with them.
	Notifications *bool `json:"notifications,omitempty" kind:"pc" label:"Show desktop notifications" group:"Notifications"`
	Notify        *bool `json:"notify,omitempty" kind:"pc" label:"Notify when a long command finishes" group:"Notifications"`
	// NotifyAfter is how many seconds a command must have run for.
	NotifyAfter        int   `json:"notifyAfter,omitempty" kind:"pc" label:"After" group:"Notifications"`
	Attention          *bool `json:"attention,omitempty" kind:"pc" label:"Mark panes that need attention" group:"Panes"`
	ReconnectAttempts  int   `json:"reconnectAttempts,omitempty" kind:"pc" label:"Reconnect attempts" group:"Hosts"`
	LogWhileConnecting *bool `json:"logWhileConnecting,omitempty" kind:"pc" label:"Show the Connection Log while connecting" group:"Hosts"`
	// StartWith is "local" or "lastHost": what a window with no host named
	// on the command line opens.
	StartWith string `json:"startWith,omitempty" kind:"pc" label:"Open at start" group:"Hosts" os:"windows,darwin,linux"`
	// ServerFallback is what a window does when GoRex's server can't run
	// on a host the user has not decided for: "ask"; "folders", which
	// tries other folders there, then plain ssh; or "plain" (fallback.go).
	ServerFallback string `json:"serverFallback,omitempty" kind:"pc" label:"When GoRex's server can't run on a host" group:"Hosts"`
	// Backup lets Android back up GoRex's data, its keys too, to the
	// user's Google account and to a new phone (mygo.SetBackup).
	Backup *bool `json:"backup,omitempty" kind:"pc" label:"Back up GoRex's data to your Google account" group:"Backup" os:"android"`
	// KeepConnections keeps the window's connection while the user is in
	// other apps, with a foreground service and its notification
	// (keepalive.go).
	KeepConnections *bool `json:"keepConnections,omitempty" kind:"pc" label:"Keep connections when GoRex is in the background" group:"Hosts" os:"android"`
}

// Hosts are this PC's settings of the ssh to hosts, which the Hosts page
// of the Defaults draws (hostsPage).
type Hosts struct {
	// Agent is the ssh agent of GoRex's ssh (openssh.SetAgent): "auto",
	// Pageant when it runs; "pageant"; or "windows", Windows' own.
	Agent string `json:"agent,omitempty" kind:"pc" label:"ssh agent" group:"ssh agent" os:"windows"`
}

// Browser is the browser of the sessions' programs.
type Browser struct {
	// Omp is the browser omp opens its pages in: "gorex", GoRex's
	// browser panes, or "chrome", tabs of the Chrome profile named
	// ChromeProfile on the computer the window runs on, through GoRex's
	// extension (web_chrome.go). A host's ChromeProfile is stored with
	// the host, by the profile's name; GoRex never uses another profile
	// when this computer has none of that name.
	Omp           string `json:"omp,omitempty" kind:"look" label:"omp's browser" group:"omp" os:"windows,darwin,linux"`
	ChromeProfile string `json:"chromeProfile,omitempty" kind:"look" label:"Chrome profile" group:"Chrome" os:"windows,darwin,linux"`
	// LivePictures is how many pictures a second the live view of a
	// Chrome tab's pane takes, 1 to 24.
	LivePictures int `json:"livePictures,omitempty" kind:"pc" label:"Live view pictures a second" group:"Chrome" os:"windows,darwin,linux"`
}

// Editor is the code editor of editor tabs and their file browser.
type Editor struct {
	// Font and Size are the editor's, the terminal's when unset.
	Font       string  `json:"font,omitempty" kind:"look" label:"Font" group:"Text"`
	Size       float32 `json:"size,omitempty" kind:"look" label:"Size" group:"Text"`
	LineHeight float32 `json:"lineHeight,omitempty" kind:"look" label:"Line height" group:"Text"`
	// WrapGuides lists the columns to draw guides at, "" for none.
	WrapGuides string `json:"wrapGuides,omitempty" kind:"look" label:"Wrap guides at columns" group:"Text"`
	SoftWrap   *bool  `json:"softWrap,omitempty" kind:"pc" label:"Soft wrap" group:"Text"`
	// DiffLayout is "split" or "unified", and DiffInline "words",
	// "characters" or "off": how the Changes mode shows a diff.
	DiffLayout  string `json:"diffLayout,omitempty" kind:"pc" label:"Changes shown" group:"Changes"`
	DiffInline  string `json:"diffInline,omitempty" kind:"pc" label:"Highlight changes within lines by" group:"Changes"`
	HiddenFiles *bool  `json:"hiddenFiles,omitempty" kind:"pc" label:"Show hidden files" group:"Files"`
	// OpenOn is "click" or "doubleClick": what opens a file of the
	// browser in the editor.
	OpenOn string `json:"openOn,omitempty" kind:"pc" label:"Open files on" group:"Files"`
	// MaxFile is the most bytes a file is opened with by itself; 0 for no
	// cap. Larger files offer Open anyway.
	MaxFile int64 `json:"maxFile,omitempty" kind:"pc" label:"Open files up to" group:"Files"`
	// Peek shows a card of a file's start as the pointer rests on its
	// row in a file browser (files_glance.go).
	Peek *bool `json:"peek,omitempty" kind:"pc" label:"Peek at files on hover" group:"Files"`
	// PreviewOnOpen opens Markdown files in Preview; MarkdownPreview is
	// "mygo" or "web": which shows it, MyGo's renderer or the web view;
	// Mermaid draws the diagrams in it and in omp's transcripts.
	PreviewOnOpen   *bool  `json:"previewOnOpen,omitempty" kind:"pc" label:"Open Markdown files in Preview" group:"Preview"`
	MarkdownPreview string `json:"markdownPreview,omitempty" kind:"pc" label:"Markdown preview" group:"Preview"`
	Mermaid         *bool  `json:"mermaid,omitempty" kind:"pc" label:"Draw Mermaid diagrams" group:"Preview"`
}

const defaultFontSize = 11.6

// builtin are the values of fields set in neither layer.
var builtin = Settings{
	V:          settingsVersion,
	Appearance: Appearance{Theme: "GoRex", ThemeLight: "GoRex", Tint: "gorex", BackgroundOpacity: new(90), WindowTitle: "host", ScrollbarWidth: 10, ScrollbarMinLength: 48, ScrollbarsAlways: off, ScrollSpeed: 100, SmoothScroll: on},
	Terminal: Terminal{
		Font: "JetBrains Mono", Size: defaultFontSize, Weight: 400, LineHeight: 1, Ligatures: on, Thicken: off,
		Cursor: "block", Blink: on, Trail: on, Scrollback: 10000, Images: 320, CompressScrollback: on, CopyOnSelect: notOnMac, OptionAsAlt: off, Bell: "mark", Identity: "ghostty", StatusNotify: on,
		CtrlCCopies: onWindows, CtrlVPastes: onWindows, InsertKeys: on, RightClickPastes: onWindows,
	},
	OMP: OMP{TSP: on, Size: 13, LineHeight: 1.5, DockWidth: 800, MessageWidth: 960, Spacing: "normal", FoldWork: on, FoldThinking: off, ThoughtLines: 1, RunningColor: "orange", Motion: on,
		FileClick: "popup", FileCtrlClick: "tab", FileLinks: on},
	Browser: Browser{Omp: "gorex", LivePictures: 5},
	Editor: Editor{
		LineHeight: 1.5, WrapGuides: "100", SoftWrap: off, DiffLayout: "split", DiffInline: "words",
		HiddenFiles: on, MaxFile: 8 << 20, OpenOn: "click", Peek: on, PreviewOnOpen: on, MarkdownPreview: "mygo", Mermaid: on,
	},
	Shell: Shell{Login: on, StartIn: "current", Resume: "ask"},
	General: General{
		ConfirmClose: off, ConfirmCloseSessions: on,
		Notifications: off, Notify: on, NotifyAfter: 8, Attention: on, ReconnectAttempts: 5,
		LogWhileConnecting: on, StartWith: "local", ServerFallback: "ask", Backup: on, KeepConnections: on,
	},
	Hosts: Hosts{Agent: "auto"},
}

var on, off = new(true), new(false)

// onWindows is on for this PC when it runs Windows: the defaults of its
// copy and paste habits. notOnMac is on except on macOS, where ⌘C
// copies: copying on select, PuTTY's and xterm's habit.
var onWindows = new(runtime.GOOS == "windows")
var notOnMac = new(runtime.GOOS != "darwin")

// field is one setting: where it is in Settings, and what its tag says.
type field struct {
	section, name string // Go names, as Settings.Appearance.Mode
	key           string // the JSON path, as appearance.mode
	kind          string // look, host or pc
	label, group  string // the row's label, and the card it is in
	note          string // what the row is for, under its label
	os            string // "" or the GOOS the field is for
	index         []int  // into Settings, for reflect
}

// fields are every setting, in the order of the sections and their
// fields, from the tags.
var fields = func() []field {
	var fs []field
	t := reflect.TypeOf(Settings{})
	for i := range t.NumField() {
		sec := t.Field(i)
		if sec.Type.Kind() != reflect.Struct {
			continue
		}
		secKey, _, _ := strings.Cut(sec.Tag.Get("json"), ",")
		for j := range sec.Type.NumField() {
			f := sec.Type.Field(j)
			key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			fs = append(fs, field{
				section: sec.Name, name: f.Name, key: secKey + "." + key,
				kind: f.Tag.Get("kind"), label: f.Tag.Get("label"), group: f.Tag.Get("group"), os: f.Tag.Get("os"),
				note:  f.Tag.Get("note"),
				index: []int{i, j},
			})
		}
	}
	return fs
}()

// value returns the field in s.
func (f field) value(s *Settings) reflect.Value {
	return reflect.ValueOf(s).Elem().FieldByIndex(f.index)
}

// isSet reports whether the field has a value in s.
func (f field) isSet(s *Settings) bool { return !f.value(s).IsZero() }

// clear unsets the field in s.
func (f field) clear(s *Settings) { f.value(s).SetZero() }

// effective combines the layers: builtin, then the Defaults' look and pc
// fields, then the host's look and host fields.
func effective(defaults, host *Settings) Settings {
	eff := builtin
	for _, f := range fields {
		if f.kind != "host" && f.isSet(defaults) {
			f.value(&eff).Set(f.value(defaults))
		}
		if f.kind != "pc" && f.isSet(host) {
			f.value(&eff).Set(f.value(host))
		}
	}
	eff.V = settingsVersion
	return eff
}

// inherited reports whether the host's value of a look field is the
// Defaults', i.e. the host does not set it.
func (f field) inherited(host *Settings) bool { return f.kind == "look" && !f.isSet(host) }

// decodeSettings reads a document, leniently: unknown fields are ignored,
// missing ones unset. A document before version 2 has the Tern Surface
// Protocol switch under the terminal; one before 3 a switch for a
// transparent terminal background, which is an opacity of 0 on, 100 off;
// one before 4 a Tern Surface Protocol switch saved off while it was
// experimental and off by default, which then follows the default, on.
func decodeSettings(b []byte) (s Settings) {
	if len(b) == 0 {
		return s
	}
	json.Unmarshal(b, &s)
	if s.V >= 4 {
		return s
	}
	var old struct {
		Appearance struct {
			Transparent *bool `json:"transparent"`
		} `json:"appearance"`
		Terminal struct {
			TSP *bool `json:"tsp"`
		} `json:"terminal"`
	}
	if s.V < 3 && json.Unmarshal(b, &old) == nil {
		if s.V < 2 && s.OMP.TSP == nil {
			s.OMP.TSP = old.Terminal.TSP
		}
		if t := old.Appearance.Transparent; t != nil && s.Appearance.BackgroundOpacity == nil {
			opacity := 100
			if *t {
				opacity = 0
			}
			s.Appearance.BackgroundOpacity = &opacity
		}
	}
	if s.OMP.TSP != nil && !*s.OMP.TSP {
		s.OMP.TSP = nil
	}
	return s
}

func defaultsPath() string { return filepath.Join(rex.Dir(), "defaults.json") }

// loadDefaults reads this PC's Defaults.
func loadDefaults() Settings {
	b, _ := os.ReadFile(defaultsPath())
	return decodeSettings(b)
}

func saveDefaults(s Settings) {
	s.V = settingsVersion
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(rex.Dir(), 0o700); err == nil {
		err = os.WriteFile(defaultsPath()+".tmp", b, 0o600)
	}
	if err == nil {
		err = os.Rename(defaultsPath()+".tmp", defaultsPath())
	}
	if err != nil {
		log.Printf("saving defaults: %v", err)
	}
}

// encodeHost encodes a host's overrides for its server: look and host
// fields only.
func encodeHost(s Settings) []byte {
	for _, f := range fields {
		if f.kind == "pc" {
			f.clear(&s)
		}
	}
	s.V = settingsVersion
	b, _ := json.Marshal(s)
	return b
}

// lookOnly returns the look fields of s, for copying a host's look.
func lookOnly(s Settings) Settings {
	for _, f := range fields {
		if f.kind != "look" {
			f.clear(&s)
		}
	}
	return s
}

// termThemes returns the terminal's colors, for light and dark windows,
// by the names in s: the app's own for "GoRex" or a name it has no theme
// for.
func termThemes(s *Settings) (light, dark *terminal.Theme) {
	light, dark = lightTerm, darkTerm
	if th, err := terminal.GhosttyTheme(s.Appearance.ThemeLight); err == nil && !strings.EqualFold(s.Appearance.ThemeLight, "GoRex") {
		light = th
	}
	if th, err := terminal.GhosttyTheme(s.Appearance.Theme); err == nil && !strings.EqualFold(s.Appearance.Theme, "GoRex") {
		dark = th
	}
	return light, dark
}

// termFontOf returns the terminal's font by s.
func termFontOf(s *Settings) terminal.Font {
	f := terminal.Font{
		Family: termFamily(s.Terminal.Font), Size: s.Terminal.Size,
		Weight: s.Terminal.Weight, LineHeight: s.Terminal.LineHeight, Thicken: is(s.Terminal.Thicken),
	}
	if !is(s.Terminal.Ligatures) {
		f.Features = []string{"-calt", "-liga"}
	}
	return f
}

func cursorOf(s *Settings) terminal.CursorStyle {
	switch s.Terminal.Cursor {
	case "bar":
		return terminal.CursorBar
	case "underline":
		return terminal.CursorUnderline
	}
	return terminal.CursorBlock
}

// copyOnSelectOf is where a selection is copied as it ends: the clipboard,
// or nowhere.
func copyOnSelectOf(s *Settings) terminal.CopyOnSelect {
	if is(s.Terminal.CopyOnSelect) {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
}

// backgroundOpacityOf is how much of the terminal colors' background
// shows, from 0 to 1: the setting's per cent, all of it when unset.
func backgroundOpacityOf(s *Settings) float32 {
	if p := s.Appearance.BackgroundOpacity; p != nil {
		return float32(max(0, min(*p, 100))) / 100
	}
	return 1
}

// scrollMultiplierOf is how far the wheel and a touchpad scroll terminal
// panes, the setting's per cent of the system's speed: a notch scrolls
// that share of 3 rows (on Windows, of the system's "lines to scroll"),
// and a touchpad that share of the fingers' distance.
func scrollMultiplierOf(s *Settings) terminal.ScrollMultiplier {
	f := float32(1)
	if s.Appearance.ScrollSpeed > 0 {
		f = float32(s.Appearance.ScrollSpeed) / 100
	}
	return terminal.ScrollMultiplier{Precision: f, Discrete: 3 * f}
}

// keybindsOf binds the copy and paste keys the settings turn on, over the
// terminal's defaults, and unbinds those turned off, so that the program
// gets them: Control+C and Control+V as Windows Terminal's, when they do
// something (performable), and Control+Insert and Shift+Insert. macOS
// has Command for these and no such settings.
func keybindsOf(s *Settings) []terminal.Keybind {
	if runtime.GOOS == "darwin" {
		return nil
	}
	bind := func(on bool, mods ui.Modifiers, key ui.Key, action terminal.Action, performable bool) terminal.Keybind {
		if !on {
			return terminal.Keybind{Mods: mods, Key: key, Action: terminal.ActionNone}
		}
		return terminal.Keybind{Mods: mods, Key: key, Action: action, Performable: performable}
	}
	return []terminal.Keybind{
		bind(is(s.Terminal.CtrlCCopies), ui.Ctrl, ui.KeyC, terminal.ActionCopy, true),
		bind(is(s.Terminal.CtrlVPastes), ui.Ctrl, ui.KeyV, terminal.ActionPaste, true),
		bind(is(s.Terminal.InsertKeys), ui.Ctrl, ui.KeyInsert, terminal.ActionCopy, false),
		bind(is(s.Terminal.InsertKeys), ui.Shift, ui.KeyInsert, terminal.ActionPaste, false),
	}
}

// rightClickOf is what a secondary click does: paste, or copy a selection,
// as Windows Terminal's, or the context menu.
func rightClickOf(s *Settings) terminal.RightClickAction {
	if is(s.Terminal.RightClickPastes) {
		return terminal.RightClickCopyOrPaste
	}
	return terminal.RightClickContextMenu
}

// is reads a *bool, false when nil.
func is(b *bool) bool { return b != nil && *b }

// applyAppearance sets the app's theme by s.
func applyAppearance(s *Settings) {
	switch s.Appearance.Mode {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

// shellOptions returns what new sessions of the host run, by s.
func shellOptions(s *Settings) rex.CreateOptions {
	o := rex.CreateOptions{Scrollback: s.Terminal.Scrollback, ImageLimit: imageLimit(s), Identity: s.Terminal.Identity, TSP: is(s.OMP.TSP)}
	if cmd := strings.TrimSpace(s.Shell.Command); cmd != "" {
		o.Command = append([]string{cmd}, strings.Fields(s.Shell.Args)...)
		o.Login = is(s.Shell.Login)
	}
	for l := range strings.SplitSeq(s.Shell.Env, "\n") {
		if l = strings.TrimSpace(l); l != "" && strings.Contains(l, "=") {
			o.Env = append(o.Env, l)
		}
	}
	return o
}

// imageLimit is the most bytes the images of a terminal take, by s, as
// terminal.Options.ImageLimit: none when they are off.
func imageLimit(s *Settings) int64 {
	if s.Terminal.Images < 0 {
		return -1
	}
	return int64(s.Terminal.Images) << 20
}

// windowScrollback is how many lines a window's terminal keeps of a
// session whose scrollback is lines (rex.ScrollbackLines when 0): a page
// of the terminal's more, which it drops whole, as the server's does, so
// that the window keeps every line the server still has. A page is a few
// hundred lines, more the narrower the terminal; 2,048 covers one down
// to about 20 columns.
func windowScrollback(lines int) int {
	if lines <= 0 {
		lines = rex.ScrollbackLines
	}
	return lines + 2048
}
