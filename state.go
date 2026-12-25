package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"gorex/internal/askpass"
	"gorex/internal/chromehub"
	"gorex/internal/openssh"
	"gorex/internal/remote"
	"gorex/internal/rex"
)

// Tab is a tab of the window: panes in a tree of splits. An editor tab
// has a file browser beside the tree, whose panes are editors; a terminal
// tab may show one too, the file panel.
type Tab struct {
	ID   int
	Kind paneKind // paneTerminal, or paneEditor for a tab of editors
	Name string   // the name the user gave it, "" to follow its panes
	Root *Node
	// Browser is the file browser left of the tree, and BrowserRatio its
	// share of the tab's width: an editor tab's always, a terminal tab's
	// while FilesOpen, which keeps it, hidden, until it shows again.
	Browser      *Pane
	BrowserRatio float32
	FilesOpen    bool
	// Focus is the pane with the focus, and Zoom the pane that fills the
	// tab, when one does.
	Focus *Pane
	Zoom  *Pane
	// recent lists the panes by when they had the focus last, the latest
	// last: closing a pane gives the focus back to the one before.
	recent []*Pane
}

// Node is a pane, or a split of two nodes.
type Node struct {
	ID     int
	Pane   *Pane
	Parent *Node
	// Vertical stacks A above B; otherwise A is left of B. Ratio is A's
	// share of the room.
	Vertical bool
	Ratio    float32
	A, B     *Node
}

// paneKind is what a pane holds.
type paneKind int

const (
	paneTerminal paneKind = iota // a terminal on a session of the server
	paneBrowser                  // the file browser of an editor tab
	paneEditor                   // a file in the code editor
	paneWeb                      // a web page in GoRex's browser (web.go)
)

// Pane is a terminal attached to a session of the server, or a file
// browser or an editor of an editor tab: Kind says which, and only that
// kind's fields are set.
type Pane struct {
	ID     int
	Kind   paneKind
	SID    string
	Tab    *Tab
	Node   *Node
	term   *terminal.Terminal
	stream *rex.Stream
	// surfaces are the session's surfaces of the Tern Surface Protocol,
	// as the server last sent them, drawn over the terminal (tsp_view.go).
	surfaces []rex.Surface
	// mirror is the window's copy of the session's surfaces, which
	// surfaces is the list of. Reveal and scroll run on the next frame;
	// focus waits for the target surface's terminal placement.
	mirror       rex.SurfaceMirror
	tspHints     []rex.SurfaceHint
	tspFocus     tspFieldFocus
	tspOut       tspOutbox
	tspReviews   map[tspViewKey]*tspReview
	tspDocs      map[tspViewKey]*tspDocState
	tspJSONViews map[tspViewKey]*tspJSONView
	tspMenus     map[tspViewKey]*tspMenuState
	// tspPending are the hints the pane acts on as it draws, waiting
	// for their nodes; hostBounds the terminal's box, as the last frame
	// laid it out.
	tspPending []tspPending
	hostBounds ui.Rect
	// tspAnchorWant are the nodes the surfaces' overlays were anchored
	// at last frame, tspAnchorAt where they draw in this one, and
	// tspAnchorNext those this frame's overlays name (overlayAnchor).
	tspAnchorWant, tspAnchorNext map[string]bool
	tspAnchorAt                  map[string]tspAnchorBox
	// keptFrames counts the frames each kept surface was drawn, by
	// anchor: its content is measured from the second.
	keptFrames map[uint32]int
	// A program can reopen the same surface id between two draws.
	frontSurface *rex.TSPNode
	// elapsed is when the window first saw each live timer of a surface
	// (by anchor and node id) and the age it had then.
	elapsed map[string]elapsedStart
	// toastActs are the toasts with an action the pane's programs
	// raised that show, by toast id: each closes when its node goes
	// (sweepToasts).
	toastActs map[string]toastNode
	// folds is how the user folded a surface's collapsible nodes (by
	// anchor and node id), over what the program said.
	folds map[string]bool
	// A preview stays expanded across content changes and culling, but
	// not across replacement, even when the program reuses the wire ID.
	codeMore map[tspViewKey]*rex.TSPNode
	tspCodes map[tspViewKey]*tspCodeView
	tspDiffs map[tspViewKey]*tspDiffView
	// Only the topmost live Tape captures keys, including during focus changes.
	tspTapes     map[tspViewKey]*tapeView
	tspTapeModal *rex.TSPNode
	// workScans are how the main regions of the pane's surfaces read as
	// runs of work, by surface image, and workFolds the runs and steps
	// the user opened, by surface image and key (tsp_fold.go).
	workScans map[uint32]*workScan
	workFolds map[string]bool
	// rails are the texts of the pane's surfaces' thoughts read as steps,
	// railOpen the steps the user opened or folded, and railSeen when
	// each streamed last, by surface image and node id (tsp_rail.go).
	rails      map[string]*railText
	railOpen   map[string]bool
	railSeen   map[string]time.Time
	tspShells  map[tspViewKey]*tspShellView
	tspOutputs map[tspViewKey]*tspOutputView
	// tspRevealAt is when the pointer was last over each message of the
	// pane's surfaces whose footer or tools show under it, by surface
	// image and node id (tspRevealing).
	tspRevealAt map[string]time.Time
	// tspScopesOpen are the pickers' groups of scopes open in their scope
	// column, by picker and group (tspScopeOpen).
	tspScopesOpen map[string]*bool
	// els is the state of the el nodes the pane draws: the user's flips
	// of their controls (tsp_el.go).
	els *tspEls
	// dockH is how tall each live surface's pinned dock was drawn (by
	// anchor), the space the surface keeps for it.
	dockH map[uint32]float32
	// tray is how each live surface's tray shows, by anchor (tsp_tray.go).
	tray map[uint32]*trayState
	// tspCard is where the dock's composer (its card, and the meter's
	// labels over it) was drawn last, in the window: the popups of its
	// fields open above it (tspOverlayAt).
	tspCard ui.Rect
	// tspMeterHot tells that the pointer was over the composer's context
	// meter in the last frame, which raises it (tspComposer).
	tspMeterHot bool
	// pasteText tells that GoRex itself pasted text into the terminal
	// (an omp prompt paste, an upload's paths), and pasteImage that the
	// paste being offered to the program is an image (pasteStatus).
	pasteText, pasteImage bool
	// composerAt is the frame that drew a live surface's composer field
	// last, composerFocused whether it had the keyboard focus then, and
	// composerFocus asks it to take it: the terminal of a pane with a
	// live dock passes the focus to it, but while termHeld, which a press
	// in the transcript sets, until the terminal loses the focus.
	// composerEmpty tells that the field held nothing to send then.
	composerAt      uint64
	composerFocused bool
	composerFocus   bool
	composerEmpty   bool
	termHeld        bool
	// tspSized is what the last frames measured of the nodes of the
	// surfaces' long lists, by surface and node, which those far from the
	// view are drawn as space of (tsp_cull.go); tspView is the terminal's
	// box as a frame last laid it out. Each inline surface has its own
	// reading position and row reporter, keyed by terminal image.
	tspSized map[tspCullKey]*tspSizedNode
	tspView  ui.Rect
	tspViews map[uint32]*tspViewport
	tspGrid  tspGrid
	// tspOverlayScroll is how far each overlay, or pane of an overlay's
	// sheet, scrolls, by node, which its scroller tracks and scroll ops
	// move; tspOverlayH how tall it was laid out, for a page.
	tspOverlayScroll map[string]*ui.ScrollState
	tspOverlayH      map[string]float32
	// hudOpen tells which of the dock's HUD pills show their popover (a
	// checklist's whole plan), by anchor and node id.
	hudOpen map[string]*bool
	// Native fields, an ordered composer paste, and picker requests.
	fields      map[tspViewKey]*tspField
	tspPaste    *tspPaste
	tspConfirms map[tspViewKey]*tspConfirm
	// files is a browser pane's tree, and edit an editor pane's file.
	files *browserState
	edit  *fileView
	// web is a browser pane's page (web.go).
	web *webPane
	// back and fwd are an editor pane's history, as a browser tab's: the
	// files it showed before the one it shows, the last nearest, and
	// those Back left, the last nearest (editor_history.go).
	back, fwd []*fileView

	// info is what the server last said of the session.
	info rex.SessionInfo
	// title is the last title the program set.
	title string
	// lastData is when the session last printed, in Unix nanoseconds.
	lastData atomic.Int64
	// attention marks a pane that rang the bell or whose program finished
	// while it was out of sight; seen clears it.
	attention bool
	// statusSeen is the program status the user last saw in the pane,
	// which a done or failed one no longer marks, and noticed when its
	// program's status last made a notification.
	statusSeen string
	noticed    time.Time
	// drawn is the frame the pane was last drawn in.
	drawn uint64
	// bounds is where the pane's card was in the last frame.
	bounds ui.Rect
	closed bool
	// restored tells that the session was made anew for a pane of a
	// saved layout whose session was gone.
	restored bool
	// ended marks the pane of a plain host whose ssh ended other than by
	// logging out: it says so, and Enter connects it again (plain.go).
	ended bool
	// endedAt is when the ssh of a plain host ended (sshEnded), which
	// comeBack starts again when it ended while GoRex was out of sight.
	endedAt  time.Time
	startDir string
}

// hostHome and hostGOOS describe the machine the window's server runs on;
// plainHost is the destination of the plain host the window shows, ""
// for another: its server is this machine's, whose sessions run ssh;
// serialLine the speed and framing of the serial host it shows, as
// "115200 8N1", "" for another.
var hostHome, _ = os.UserHomeDir()
var hostGOOS = runtime.GOOS
var plainHost, serialLine string

// setHost takes the machine the window's server runs on, of b, from its
// hello. A remote server too old to tell its OS runs on Linux.
func setHost(h rex.Hello, b binding) {
	hostGOOS = h.Host.GOOS
	if hostGOOS == "" {
		hostGOOS = runtime.GOOS
		if b.remote {
			hostGOOS = "linux"
		}
	}
	hostHome = h.Host.Home
	if hostHome == "" && !b.remote {
		hostHome, _ = os.UserHomeDir()
	}
	plainHost, serialLine = "", b.line
	if b.plain {
		plainHost = b.target.Spec
	}
}

// App is the state of GoRex's window.
type App struct {
	win    *mygo.Window
	client *rex.Client
	hello  rex.Hello
	// pcHost is this machine as its server told, last the window was
	// on it, for its icon in the host list.
	pcHost rex.HostInfo
	// err shows in a banner, with errAction a button running errRun when
	// there is something to do about it.
	err       string
	errAction string
	errRun    func()
	// restartNext has the next connection restart the host's server.
	restartNext bool
	// upgrades counts the window's upgrades of its server, which stop when
	// another GoRex keeps upgrading it back.
	upgrades upgradeGuard

	// bind is the server the window shows the sessions of, and link the
	// ssh that reaches it when it is remote. status tells how connecting
	// to it goes, "" once connected; gen counts the attempts, the latest
	// one the only one to go on.
	bind     binding
	link     *remote.Link
	status   string
	connDown bool // gave up connecting: status tells why
	gen      atomic.Int64
	stateKey string
	// connLog is what connecting printed, for the Connection Log.
	connLogMu sync.Mutex
	connLog   []string
	logOpen   bool
	logAuto   bool // the log opened by itself, for connecting: it closes by itself
	// logScroll is how far the log is scrolled, and logShown how many
	// lines it showed last, to follow new ones while at the end.
	logScroll ui.ScrollState
	logShown  int
	// login is what ssh asks while the window connects, which the window
	// shows until answered, loginText what the user types into it. ssh
	// asks through askSrv, started once, or askErr why it could not.
	login     *loginPrompt
	loginText string
	askOnce   sync.Once
	askSrv    *askpass.Server
	askErr    error
	// cantRun is the question of what to do on a host where GoRex's
	// server can't run (fallback.go).
	cantRun *cantRunAsk
	// hostForm is the host dialog's, while it shows (hostedit.go).
	hostForm *hostForm
	// hostLabel is the user's name for the host the window shows, from
	// its dialog (labelOf), "" for none.
	hostLabel string
	// remotes are the known remote servers, for the palette.
	remotes []savedRemote
	// defaults are this PC's settings, host the current host's overrides,
	// and eff what applies: see Settings. termOpts is what the panes'
	// terminals were made with, to make them anew when it changes.
	defaults, host, eff Settings
	// defEff is what the Defaults give on their own, over the built-in
	// values: what the Defaults pages show.
	defEff   Settings
	termOpts string
	// material is the window material applied last.
	material    string
	settingsDue bool
	settingsErr string
	settings    settingsUI

	tabs   []*Tab
	active int
	nextID int
	// keptEdits are editor buffers with unsaved changes kept across a
	// reconnect, by path, until a pane takes them over.
	keptEdits map[string]*fileView
	// watched are the folders the server watches for the window, on
	// watchClient; watchWant is syncWatches' list of those it should.
	watched     map[string]bool
	watchClient *rex.Client
	watchWant   map[string]bool
	// dark is whether the window's theme was dark in the last frame, k
	// the palette it drew with, for what paints outside a frame;
	// reduceMotion whether the desktop asked for less motion; uiTheme
	// the theme a frame draws with, MyGo's with the scroll bars the
	// settings ask for.
	dark         bool
	k            *colors
	reduceMotion bool
	uiTheme      ui.Theme
	// tsp is how surfaces are drawn, by the OMP settings (tspLook).
	tsp tspStyle
	// chromeLinks are the window's connections to the hubs of Chrome
	// profiles, by profile folder, under chromeMu (web_chrome.go);
	// chromeAsked the troubles the window asked about once, chromeSetup
	// what Settings › Browser last found of the chosen profile, and when.
	chromeMu      sync.Mutex
	chromeLinks   map[string]*chromeLink
	chromeAsked   map[string]bool
	chromeSetup   chromehub.Setup
	chromeNames   []string
	chromeAt      time.Time
	chromeLooking bool

	// focusReq asks the view to give the keyboard focus to a pane's
	// terminal.
	focusReq *Pane
	// keyMods are the modifiers the key bar of a phone holds for the
	// next key, Ctrl or Alt (keybar.go).
	keyMods ui.Modifiers
	// keyForm is the dialog of a key of GoRex's own being made, replaced,
	// renamed or deleted; keyList the keys, keyErr why they can't be read,
	// and keyUses how many saved hosts use each (keys_view.go).
	keyForm *keyForm
	keyList []remote.Key
	keyErr  string
	keyUses map[string]int
	// backup is the backups of GoRex's data Android was last told to make,
	// on or off (applySettings); nil before it is told.
	backup *bool
	// keeping is the host the foreground service keeps the connection
	// to, "" while none runs (keepalive.go); awaySince is when GoRex left
	// the screen, and lostAt when the window lost its connection.
	keeping   string
	awaySince time.Time
	lostAt    time.Time
	// tspHead tells that a surface's head slot is being drawn, whose
	// text is not selectable: a click on it folds.
	tspHead   bool
	tspGroup  tspButtonGroup
	tspReview *tspReview
	// elCut tells that the items of a one-line run whose block cuts its
	// text with an ellipsis (text-overflow) are being drawn: they shrink
	// and end in "…" where the block is too narrow (tsp_el.go elRun).
	elCut bool
	// tspJobRow tells that a job widget's bar or meter row is being
	// drawn, whose label is small (trayText's job widget roles).
	tspJobRow bool
	// tspUsageRow tells that omp's usage line under an answer is being
	// drawn, whose texts are small and faint.
	tspUsageRow bool
	// tspJobsEmpty tells that omp's empty jobs sheet is being drawn,
	// whose icon sits in a tile, as Tern's.
	tspJobsEmpty bool
	// tspList and tspSelected are the list being drawn and its selected
	// item; tspOverlays the overlays of the surface being drawn, which
	// float over it after it.
	tspList, tspListRole, tspSelected string
	tspOverlays                       []*rex.TSPNode
	tspFooter                         *rex.TSPNode // drawn below the scrolling body
	// tspDock is the dock region of the surface being drawn, which
	// floats at the bottom of the pane after it; tspPinned tells that
	// what is being drawn is pinned over the pane (the dock, overlays),
	// where the scrollback does not move it.
	tspDock   *rex.TSPNode
	tspPinned bool
	// tspInRow tells that the node being drawn is a child of a row,
	// which then sizes it: a row in a row takes its content's width.
	tspInRow bool
	// trayAt is what the dock being drawn has of omp's tray; trayEye
	// tells that the tray card being drawn is of the subagent the
	// composer views, and trayRunning that it still runs (tsp_tray.go).
	trayAt      trayDock
	trayEye     bool
	trayRunning bool
	// tspFieldBare draws the fields being drawn without a box of their
	// own, as the dock's composer card is theirs (tspComposer).
	tspFieldBare bool
	// tspFlat counts the tool bodies being drawn: the cards and tools in
	// one are drawn bare, as sections of its frame. Keep the innermost
	// tool and its current file row for links to the lines they name.
	tspFlat     int
	tspToolBody *rex.TSPNode
	tspRowFile  tspToolFile
	// A code preview in a folded tool opens the tool; once open its
	// code shows whole, not behind a second disclosure.
	tspToolOpen bool
	tspToolFold *rex.TSPNode
	// tspBeading tells that a running call's body is being drawn, whose
	// helper call rows leave their beads in tspBeads for its line
	// (tspRunLine).
	tspBeading bool
	tspBeads   []tspBead
	// tspPane is the pane whose surfaces are being drawn, over which
	// their file links open; tspLinkClicked tells that a click in this
	// frame opened a file link, which a head around it does not fold.
	tspPane        *Pane
	tspLinkClicked bool
	// tspReveal are the nodes the pane being drawn is to bring into
	// view, by id, with where;
	// tspSearchArmed the prefs search field clicked, which draws a caret
	// until the program's search takes it (tspPrefsView.search).
	tspReveal      map[string]string
	tspSearchArmed string
	// tspLogged is the layout tspLayoutLog logged last, by pane and
	// surface.
	tspLogged     map[string]string
	tspFrameStart time.Time
	// Content-addressed pictures and the viewer over a pane.
	tspBlobs tspBlobCache
	tspZoom  *tspViewer
	// ansiThemes are the terminal's themes by the appearance's names, for
	// the colors of programs' output in surfaces (ansiPalette).
	ansiThemes struct {
		key         string
		light, dark *terminal.Theme
	}
	// tspSVGs are the SVGs surfaces show (charts), parsed for a theme,
	// by theme and source.
	tspSVGs map[string]*tspSVG
	// tspMermaids are the Mermaid diagrams surfaces show, drawn for a
	// theme, by theme and source (tsp_mermaid.go).
	tspMermaids map[string]*tspMermaid
	// tspCard is the hover card showing, or about to (tsp_hovercard.go).
	tspCard tspHoverCard
	// tspInOverlay tells that an overlay's nodes are being drawn, which
	// draw as Tern's sheets do.
	tspInOverlay bool
	// Slash commands and path completions put the detail beside the
	// label so the choices fit between the draft and the pane edge.
	tspCompleting bool
	// tspInRun tells that a segment of a run's box is being drawn
	// (tspRun), which draws no frame of its own.
	tspInRun bool
	// tspInToolCommand tells that a tool's card inside a run's box is
	// being drawn (omp.tool.bash.command-tool): its output comes whole,
	// and shows its end with Expand as the run's own output does.
	tspInToolCommand bool
	// tspMarked is the node tspMark is drawing inside its mark's box, so
	// that tspNode draws the node itself.
	tspMarked *rex.TSPNode
	// tspShowTools tells that the message being drawn (an answer, a
	// prompt) is under the pointer, or left it a moment ago: its footer
	// or tools show (tspRevealing).
	tspShowTools bool
	// tspThoughtBody is how a thought's Markdown draws while one is
	// being drawn (tspThought), nil else.
	tspThoughtBody *tspThoughtLook
	// tspTaken are the thought sections of the replies of the main
	// region being drawn that its runs of work draw in their place;
	// tspWorkDraw tells that a run is drawing a step's blocks, and
	// tspUnfold the nodes of a step the user opened, which show what
	// they fold (tsp_fold.go).
	tspTaken    map[string]bool
	tspWorkDraw bool
	tspUnfold   map[string]bool
	tspGallery  *workRun // while drawing a run with result pictures
	// tspCurrentThought is the thought section the main region being
	// drawn ends with, which nothing follows (tsp_rail.go).
	tspCurrentThought string
	// tspUserBody tells that a prompt bubble's Markdown is being drawn
	// (tspPrompt): Tern's 1.5 lines and 8 DIP between paragraphs.
	tspUserBody bool
	// peek is the file shown in the popup over a pane, nil for none
	// (tsp_files.go).
	peek *filePeek
	// glance is the Peek card of a file browser's row showing, or about
	// to, and glances what it shows of each file (files_glance.go).
	glance  fileGlance
	glances map[string]*glanceData
	// fileClip is the file a file browser cut or copied, nil for none
	// (files_ops.go).
	fileClip *fileClip
	// rebuilt tells that a development build's file changed since it
	// started, which a banner offers to reload (reload.go).
	rebuilt bool
	// fileKnown is what the host said of the paths messages name as code
	// (tspCodeLinker).
	fileKnown map[string]*fileAnswer
	// tspPal is the palette of the surface being drawn, the variant for
	// the window's appearance (surfaceColors); tspPalettes the programs'
	// palettes parsed, by palette and appearance.
	tspPal      tspPalette
	tspPalettes map[tspPaletteKey]tspPalette

	// The command palette, the host's popover and the tab being renamed.
	paletteOpen  bool
	paletteQuery string
	paletteSel   int
	hostOpen     bool
	// hostQuery is what is typed in the host's popover, which filters its
	// hosts or is an ssh destination, hostSel the row of those shown the
	// arrows chose, counting from 1 (0 for none), and hostErr why
	// connecting failed; hostForget is the key of the host its list asks
	// to forget.
	hostQuery  string
	hostSel    int
	hostErr    string
	hostForget string
	// closeAsk holds the exact sessions a mobile close would end.
	closeAsk *sessionClose
	// restartAsk has the window ask before its session server restarts.
	restartAsk bool
	// resumeOffers are the programs the window asks whether to bring
	// back, after the server restarted (resume.go).
	resumeOffers []resumeOffer
	// importForm is the import dialog of PuTTY's and KiTTY's sessions,
	// and convertKey the palette's dialog converting a PuTTY key.
	importForm   *importForm
	convertKey   *ppkForm
	renaming     *Tab
	renameText   string
	renameFocus  bool
	saveDue      bool
	lastSave     time.Time
	quitting     bool
	focusedWin   bool
	lastSnapshot string
	title        string
	// drag is a pane being dragged by its header (pane_drag.go).
	drag paneDragging
	// treeBox is the box the tab's tree of splits was laid out in last.
	treeBox ui.Rect

	// frame counts the window's frames, and gainedFocus tells that the
	// window got the focus in this one: for the panes that start showing
	// in the window in use (claimSize).
	frame       uint64
	gainedFocus bool
	// drawn counts the frames the window drew, of one or more passes of
	// the view each (frame counts those), and drawnAt is when the last
	// started: for what a pass measures of the frame before (tsp_cull.go).
	drawn   uint64
	drawnAt time.Time
	// tspGen counts the changes of the surfaces' style (applySettings),
	// which what was measured of their nodes is good for.
	tspGen int
	// tspCull is how the inline surface being drawn leaves out the nodes
	// far from the view (tsp_cull.go); off between surfaces.
	tspCull tspCulling
	// tspHeld finds the node a scrolled-back surface's content is placed
	// by, as the content is built (tspHolding); off between surfaces.
	tspHeld tspHolding
	// tspSheet is how the overlay being drawn lays out its panes, nil for
	// one that scrolls whole; tspScrolled the scrollers of overlays and
	// panes drawn this frame, whose scroll stays (surfaceOverlays).
	tspSheet    *tspSheetLayout
	tspScrolled map[string]bool

	// posted are changes to make in the next frame, from terminals of a
	// view without a window, as in tests.
	postMu sync.Mutex
	posted []func()
	// toasts are queued from other goroutines, for the next frame to
	// show (AddToast needs the frame's context), and toastCloses the
	// ids of those to close.
	toastQueue  []ui.Toast
	toastCloses []string
	// tspToastLast is the id of the program toast shown last, which a
	// new one takes the place of (tspToast).
	tspToastLast string
	// services keeps redraw requests available to menu callbacks.
	services ui.Services
}

func (a *App) post(fn func()) {
	a.postMu.Lock()
	a.posted = append(a.posted, fn)
	a.postMu.Unlock()
}

// later changes the tree of tabs and panes once the frame building now
// is built, as closing what it is building would pull it from under it.
func (a *App) later(c *ui.Context, fn func()) {
	a.post(fn)
	c.Invalidate()
}

// runPosted makes the changes posted since the last frame.
func (a *App) runPosted() {
	a.postMu.Lock()
	fns := a.posted
	a.posted = nil
	a.postMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (a *App) id() int {
	a.nextID++
	return a.nextID
}

func (a *App) tab() *Tab {
	if a.active >= 0 && a.active < len(a.tabs) {
		return a.tabs[a.active]
	}
	return nil
}

// panes returns the panes of a node in order, left to right and top to
// bottom.
func (n *Node) panes() []*Pane {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		return []*Pane{n.Pane}
	}
	return append(n.A.panes(), n.B.panes()...)
}

func (t *Tab) panes() []*Pane { return t.Root.panes() }

// setFocus gives a pane the focus of its tab.
func (t *Tab) setFocus(p *Pane) {
	if p == nil {
		return
	}
	t.Focus = p
	p.attention = false
	t.recent = slices.DeleteFunc(t.recent, func(q *Pane) bool { return q == p })
	t.recent = append(t.recent, p)
}

// newPane makes a pane with a new session in dir; one with no session, and
// a message, when the server can't start it.
func (a *App) newPane(dir string, cols, rows int) *Pane {
	return a.startPane(dir, cols, rows, nil)
}

// startPane makes a pane with a new session in dir, as newPane, which
// brings back a program by its resume command when resume is set: in a
// plain shell when the server can't.
func (a *App) startPane(dir string, cols, rows int, resume *rex.ResumeCommand) *Pane {
	if cols <= 0 {
		cols, rows = 80, 24
	}
	client := a.client
	var info rex.SessionInfo
	o := shellOptions(&a.eff)
	o.Dir, o.Cols, o.Rows = dir, cols, rows
	var err error
	switch {
	case a.bind.plain:
		// A plain host's sessions run ssh to it, whatever its shell,
		// with the agent GoRex's ssh uses.
		o.Command, err = plainCommand(a.bind)
		o.Login = false
		if sock := openssh.AgentSock(); sock != "" {
			o.Env = append(o.Env, "SSH_AUTH_SOCK="+sock)
		}
	case a.bind.serial != "":
		// A serial host's session is its port's.
		r, _ := findRemote(a.bind.serial)
		o.Serial = serialOptions(r)
	default:
		o.Resume = resume
	}
	if err != nil {
		client = nil
	} else if client == nil {
		err = errors.New("not connected to the server")
	}
	if client != nil {
		info, err = client.Create(o)
	}
	if err != nil && o.Resume != nil && client != nil && !closed(client.Closed()) {
		log.Printf("bringing back %q: %v", o.Resume.Argv, err)
		o.Resume = nil
		info, err = client.Create(o)
	}
	if err != nil && dir != hostHome && client != nil && !closed(client.Closed()) {
		// The server answered, so the directory may be gone: the home
		// directory then.
		log.Printf("creating a session in %s: %v", dir, err)
		dir = hostHome
		o.Dir = dir
		info, err = client.Create(o)
	}
	if err != nil {
		log.Printf("creating a session: %v", err)
		a.err = err.Error()
		info = rex.SessionInfo{ID: "", Exited: true}
	}
	p := &Pane{ID: a.id(), SID: info.ID, info: info, startDir: dir}
	if p.info.Dir == "" {
		p.info.Dir = dir
	}
	a.attach(p, cols, rows)
	return p
}

// closed reports whether a channel is closed, without waiting.
func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// attach makes the pane's terminal, attached to its session.
func (a *App) attach(p *Pane, cols, rows int) {
	if a.tspZoom != nil && a.tspZoom.pane == p {
		a.tspZoom = nil
	}
	light, dark := termThemes(&a.eff)
	if p.SID == "" {
		term, err := terminal.New(terminal.Options{Conn: nopConn{}, Transparent: true, Font: termFont, Theme: light, DarkTheme: dark})
		if err == nil {
			term.Feed([]byte("\x1b[31mCould not start a session: " + a.err + "\x1b[0m\r\n"))
			p.term = term
		}
		return
	}
	client := a.client
	plain := a.bind.plain
	p.stream = client.Stream(p.SID, cols, rows)
	p.stream.OnData = func(int) { p.lastData.Store(time.Now().UnixNano()) }
	p.stream.UseMotion(a.reduceMotion)
	// The terminal's callbacks change the state on the main thread, in
	// the window that made the pane, as long as it is open.
	win := a.win
	update := func(fn func()) {
		if win != nil {
			win.Update(fn)
		} else {
			a.post(fn)
		}
	}
	// stream tells the terminal made here apart from one made later for
	// the same pane, as when the settings remake it: its exit is not the
	// session's.
	stream := p.stream
	p.tspViews = nil
	p.tspGrid = tspGrid{}
	p.tspOut.send = stream.TSPEvent
	p.tspFocus = tspFieldFocus{}
	p.sweepTSPPaste()
	stream.OnSurfaces(func(set *rex.SurfaceSet, updates []rex.SurfaceUpdate) {
		update(func() {
			if p.stream != stream {
				return
			}
			// The window mirrors the session's surfaces: whole as it
			// attaches, then by the ops the programs apply.
			if set != nil {
				p.mirror.Reset(set)
				p.sweepTSPConfirms()
			}
			for _, u := range updates {
				hints, ok := p.mirror.Update(u)
				if !ok {
					log.Printf("tsp: an update of surfaces out of order (%d after %d)", u.V, p.mirror.Version())
					break
				}
				p.sweepTSPConfirms()
				a.queueTSPHints(p, hints)
			}
			sfs := p.mirror.List()
			p.surfaces = sfs
			if len(sfs) == 0 && a.tspZoom != nil && a.tspZoom.pane == p {
				a.tspZoom = nil
			}
			p.sweepTimers()
			oldTape := p.tspTapeModal
			p.sweepTSPViews()
			if oldTape != nil && p.tspTapeModal == nil && a.tab() != nil && a.tab().Focus == p {
				a.focusReq = p
			}
			a.sweepToasts(p)
			// win.Update already requests a frame. A surface update
			// changes no saved window layout.
		})
	})
	stream.OnBlob(func(id, mime string, data []byte) {
		update(func() {
			if p.stream == stream && !p.closed {
				a.tspStoreBlob(id, mime, data)
			}
		})
	})
	term, err := terminal.New(terminal.Options{
		Conn: p.stream,
		// The server's terminal lays out the program's output; this one
		// shows its frames, at the size the server says.
		ResizeByConn: true,
		// The anchors of programs' surfaces, which the server places and
		// its Mirror carries here (tsp_view.go).
		AppImages:         struct{ First, Last uint32 }{rex.TSPImageFirst, rex.TSPImageLast},
		Font:              termFont,
		Theme:             light,
		DarkTheme:         dark,
		Transparent:       backgroundOpacityOf(&a.eff) == 0,
		BackgroundOpacity: backgroundOpacityOf(&a.eff),
		Cursor:            cursorOf(&a.eff),
		NoBlink:           !is(a.eff.Terminal.Blink),
		CursorTrail:       is(a.eff.Terminal.Trail),
		// The server's lines and more: a terminal drops whole pages
		// of its oldest lines, so this one keeps every line the
		// server's does (windowScrollback).
		ScrollbackLines:  windowScrollback(a.eff.Terminal.Scrollback),
		OptionAsAlt:      is(a.eff.Terminal.OptionAsAlt),
		CopyOnSelect:     copyOnSelectOf(&a.eff),
		ScrollMultiplier: scrollMultiplierOf(&a.eff),
		SmoothScroll:     is(a.eff.Appearance.SmoothScroll),
		NoCompression:    !is(a.eff.Terminal.CompressScrollback),
		Keybinds:         keybindsOf(&a.eff),
		RightClick:       rightClickOf(&a.eff),
		// Images of the Kitty graphics protocol, in the memory the
		// settings give them.
		ImageLimit: imageLimit(&a.eff),
		OnZoom: func(z terminal.Zoom) bool {
			update(func() {
				if z.Reset {
					a.defaultFontSize()
				} else {
					a.stepFontSize(z.Steps)
				}
			})
			return true
		},
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			if p.tspTapeModal != nil || a.tspConfirmKey(p, mods, key) || key != ui.KeyEscape && p.tspReviewLocked() {
				return true
			}
			if p.ended {
				// The ssh of a plain host ended: Enter connects again,
				// and other keys go nowhere.
				if key == ui.KeyEnter {
					update(func() { a.restartPane(p) })
				}
				return true
			}
			// Typing in a pane makes this window the one in use.
			a.claimSize(p)
			return false
		},
		// The letter typed after the key bar's Ctrl or Alt goes with it.
		OnText: func(text string) bool {
			if p.tspTapeModal != nil || a.tspConfirmKey(p, 0, ui.KeyUnknown) || p.tspReviewLocked() {
				return true
			}
			if a.keyMods == 0 || p.term == nil {
				return false
			}
			took := a.barText(p.term, text)
			update(func() {}) // the bar lets go of its key
			return took
		},
		OnPasteStatus: func(pr terminal.PasteProgress) {
			update(func() {
				if p.stream == stream && !p.closed {
					a.pasteStatus(p, pr.Status, int(pr.Sent), int(pr.Total))
				}
			})
		},
		// Files dropped on a host's terminal go to the host first, and
		// their paths there are pasted; on this machine's, the terminal
		// pastes their own.
		OnDrop: func(paths []string) bool {
			if !a.bind.host() {
				return false
			}
			a.dropOnTerminal(p, paths)
			return true
		},
		OnTitle: func(title string) {
			update(func() { p.title = title })
		},
		OnClear: func(terminal.Clear) bool {
			// The server's terminal clears, and its next frame shows it.
			go stream.Clear()
			return true
		},
		OnExit: func(int) {
			// The stream also ends when the connection to the server
			// is lost: then the pane stays, for when it comes back.
			go func() {
				if !serverAnswers(client) {
					return
				}
				code := 0
				if plain {
					code = exitCode(client, p.SID)
				}
				update(func() {
					if p.closed || a.quitting || p.stream != stream {
						return
					}
					if code != 0 {
						// ssh lost the host, or could not reach it.
						a.sshEnded(p, code)
						return
					}
					a.closePane(p)
				})
			}()
		},
	})
	if err != nil {
		log.Printf("terminal: %v", err)
		a.err = err.Error()
		return
	}
	// Until the server tells the session's size, the terminal has the
	// size the session had, which the server's next frames are drawn at.
	term.Resize(cols, rows)
	stream.OnSize(term.Resize)
	p.term = term
}

// serverAnswers reports whether the server still answers: a session's
// stream that ends while it does ended with its session, not with the
// connection.
func serverAnswers(client *rex.Client) bool {
	_, err := client.Hello()
	return err == nil
}

// nopConn is the Conn of a terminal that only shows what the app feeds it.
type nopConn struct{}

func (nopConn) Read([]byte) (int, error)    { select {} }
func (nopConn) Write(p []byte) (int, error) { return len(p), nil }
func (nopConn) Close() error                { return nil }

// ring takes a session's bell: the pane asks for attention when it is
// out of sight, and the system's sound plays, as the settings say.
func (a *App) ring(p *Pane) {
	bell := a.eff.Terminal.Bell
	if bell == "none" {
		return
	}
	if t := a.tab(); (t == nil || t.Focus != p || p.Tab != t || !a.focusedWin) && is(a.eff.General.Attention) {
		p.attention = true
	}
	if bell == "sound" {
		mygo.Shell.Beep()
	}
}

// newTab opens a tab with a shell in dir, after the active tab; none while
// the window connects to its server.
func (a *App) newTab(dir string) *Tab {
	if a.client == nil || a.onePane() {
		return nil
	}
	t := &Tab{ID: a.id()}
	p := a.newPane(dir, 0, 0)
	t.Root = &Node{ID: a.id(), Pane: p}
	p.Tab, p.Node = t, t.Root
	t.setFocus(p)
	at := min(a.active+1, len(a.tabs))
	a.tabs = slices.Insert(a.tabs, at, t)
	a.active = at
	a.focusReq = p
	a.changed()
	return t
}

// currentDir returns the directory new panes open in: the focused pane's,
// or the home directory, as the settings say.
func (a *App) currentDir() string {
	if a.eff.Shell.StartIn == "home" {
		return hostHome
	}
	if t := a.tab(); t != nil {
		if p := t.treeFocus(); p != nil && p.info.Dir != "" {
			return p.info.Dir
		}
	}
	return hostHome
}

// split splits the focused pane, the new pane right of it or below it: a
// shell in a terminal tab, an empty editor in an editor tab. From the
// file browser, the editor pane focused last splits. While the file popup
// shows, its file is kept in a split instead.
func (a *App) split(vertical bool) *Pane {
	if a.peek != nil {
		a.keepPeek(vertical)
		return nil
	}
	t := a.tab()
	if t == nil || t.Focus == nil || a.client == nil || a.onePane() {
		return nil
	}
	old := t.treeFocus()
	if old == nil {
		return nil
	}
	return a.splitPane(old, vertical)
}

// splitPane splits a pane of the tree: an empty editor beside it in an
// editor tab, else a shell, in the folder of the pane's file when it is an
// editor (of a terminal tab).
func (a *App) splitPane(old *Pane, vertical bool) *Pane {
	t := old.Tab
	var p *Pane
	if t.Kind == paneEditor {
		p = a.newEditorPane("")
	} else {
		cols, rows := 80, 24
		if old.term != nil {
			cols, rows = old.term.Size()
			if vertical {
				rows = max(rows/2, 2)
			} else {
				cols = max(cols/2, 10)
			}
		}
		dir := a.currentDir()
		if old.Kind == paneEditor && old.edit.path != "" {
			dir = dirName(old.edit.path)
		}
		p = a.newPane(dir, cols, rows)
	}
	a.splitWith(old, p, vertical)
	return p
}

// splitWith puts pane p beside old in old's tab, right of it or below it,
// and gives it the focus.
func (a *App) splitWith(old, p *Pane, vertical bool) {
	t := old.Tab
	t.Zoom = nil
	n := old.Node
	p.Tab = t
	left := &Node{ID: a.id(), Pane: old, Parent: n}
	right := &Node{ID: a.id(), Pane: p, Parent: n}
	old.Node, p.Node = left, right
	n.Pane, n.A, n.B, n.Vertical, n.Ratio = nil, left, right, vertical, 0.5
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

// treeFocus is the focused pane of the tree: the focused pane, or, when
// the file browser has the focus, the pane of the tree focused last.
func (t *Tab) treeFocus() *Pane {
	if t.Focus != nil && t.Focus.Kind != paneBrowser {
		return t.Focus
	}
	for i := len(t.recent) - 1; i >= 0; i-- {
		if p := t.recent[i]; p.Kind != paneBrowser && !p.closed {
			return p
		}
	}
	if ps := t.panes(); len(ps) > 0 {
		return ps[0]
	}
	return nil
}

// closePane closes a pane and ends its session; a file browser is its
// tab's and does not close.
func (a *App) closePane(p *Pane) {
	if p.closed || p.Kind == paneBrowser {
		return
	}
	p.closed = true
	if p.term != nil {
		p.term.Close()
	}
	if p.Kind == paneEditor {
		a.dropPreview(p.edit)
		p.edit.gone = true
	}
	if p.Kind == paneWeb {
		a.dropWeb(p)
	}
	if sid := p.SID; sid != "" {
		c := a.client
		go c.Kill(sid)
	}
	a.unlinkPane(p)
}

// unlinkPane takes a pane out of its tab's tree, the other side of its
// split taking its place, or closes the tab it was the last pane of.
func (a *App) unlinkPane(p *Pane) {
	t := p.Tab
	if t.Zoom == p {
		t.Zoom = nil
	}
	t.recent = slices.DeleteFunc(t.recent, func(q *Pane) bool { return q == p })
	n := p.Node
	if n.Parent == nil {
		a.removeTab(t)
		return
	}
	parent := n.Parent
	other := parent.A
	if other == n {
		other = parent.B
	}
	// The other side takes the parent's place.
	parent.Pane, parent.A, parent.B, parent.Vertical, parent.Ratio = other.Pane, other.A, other.B, other.Vertical, other.Ratio
	if parent.Pane != nil {
		parent.Pane.Node = parent
	} else {
		parent.A.Parent, parent.B.Parent = parent, parent
	}
	if t.Focus == p {
		next := (*Pane)(nil)
		if k := len(t.recent); k > 0 {
			next = t.recent[k-1]
		} else if ps := t.panes(); len(ps) > 0 {
			next = ps[0]
		}
		t.Focus = nil
		t.setFocus(next)
	}
	if a.tab() == t {
		a.focusReq = t.Focus
	}
	a.changed()
}

// moveToEditorTab moves an editor pane of a terminal tab, as it is, into
// the editor tab.
func (a *App) moveToEditorTab(p *Pane) {
	t := a.editorTabFor(dirName(p.edit.path))
	if t == nil {
		return
	}
	a.unlinkPane(p)
	a.putInTab(t, p)
}

// editorTabFor is the first editor tab, or a new one rooted at dir; nil
// when there can be none.
func (a *App) editorTabFor(dir string) *Tab {
	for _, t := range a.tabs {
		if t.Kind == paneEditor {
			return t
		}
	}
	return a.newEditorTab(dir)
}

// putInTab puts an editor pane of no tab in tab t, shown and focused: in
// place of the tab's focused editor when that shows no file, else in a
// split beside it.
func (a *App) putInTab(t *Tab, p *Pane) {
	for i, x := range a.tabs {
		if x == t {
			a.selectTab(i)
		}
	}
	target := t.treeFocus()
	if target == nil {
		return
	}
	if target.Kind == paneEditor && target.edit.path == "" && !target.edit.modified() {
		target.closed, target.edit.gone = true, true
		n := target.Node
		n.Pane, p.Node, p.Tab = p, n, t
		t.recent = slices.DeleteFunc(t.recent, func(q *Pane) bool { return q == target })
		if t.Zoom == target {
			t.Zoom = nil
		}
		t.Focus = nil
		t.setFocus(p)
		a.focusReq = p
		a.changed()
		return
	}
	a.splitWith(target, p, false)
}

func (a *App) removeTab(t *Tab) {
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return
	}
	a.tabs = slices.Delete(a.tabs, i, i+1)
	if a.active > i || a.active >= len(a.tabs) {
		a.active = max(a.active-1, 0)
	}
	if a.renaming == t {
		a.renaming = nil
	}
	if len(a.tabs) == 0 {
		if !newWindows {
			// A phone's window can't close: a new tab on the host takes
			// the last one's place, or, while the window connects, none.
			if t := a.newTab(hostHome); t == nil {
				a.changed()
			}
			return
		}
		a.changed()
		a.save()
		if a.win != nil {
			a.win.Close()
		}
		return
	}
	if nt := a.tab(); nt != nil {
		a.focusReq = nt.Focus
	}
	a.changed()
}

// closeTab closes a tab and ends the sessions of its panes.
func (a *App) closeTab(t *Tab) {
	for _, p := range t.allPanes() {
		p.closed = true
		if p.term != nil {
			p.term.Close()
		}
		if p.Kind == paneEditor {
			a.dropPreview(p.edit)
			p.edit.gone = true
		}
		if p.Kind == paneWeb {
			a.dropWeb(p)
		}
		if p.SID != "" {
			go a.client.Kill(p.SID)
		}
	}
	a.removeTab(t)
}

// allPanes is the panes of the tree and the file browser, when it shows.
func (t *Tab) allPanes() []*Pane {
	ps := t.panes()
	if t.showsFiles() {
		ps = append([]*Pane{t.Browser}, ps...)
	}
	return ps
}

// showsFiles reports whether the tab shows its file browser: an editor
// tab always, a terminal tab while its file panel is open.
func (t *Tab) showsFiles() bool {
	return t.Browser != nil && (t.Kind == paneEditor || t.FilesOpen)
}

func (a *App) selectTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.active = i
	t := a.tabs[i]
	if t.Focus != nil {
		t.Focus.attention = false
	}
	a.focusReq = t.Focus
	a.changed()
}

// moveFocus gives the focus to the pane next to the focused one, toward
// dx, dy.
func (a *App) moveFocus(dx, dy int) {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Zoom != nil {
		return
	}
	from := t.Focus.bounds
	cx, cy := from.X+from.W/2, from.Y+from.H/2
	var best *Pane
	bestScore := float32(1e9)
	for _, p := range t.allPanes() {
		if p == t.Focus {
			continue
		}
		r := p.bounds
		var dist, overlap float32
		switch {
		case dx > 0:
			dist = r.X - (from.X + from.W)
			overlap = min(r.Y+r.H, from.Y+from.H) - max(r.Y, from.Y)
		case dx < 0:
			dist = from.X - (r.X + r.W)
			overlap = min(r.Y+r.H, from.Y+from.H) - max(r.Y, from.Y)
		case dy > 0:
			dist = r.Y - (from.Y + from.H)
			overlap = min(r.X+r.W, from.X+from.W) - max(r.X, from.X)
		default:
			dist = from.Y - (r.Y + r.H)
			overlap = min(r.X+r.W, from.X+from.W) - max(r.X, from.X)
		}
		if dist < -4 || overlap <= 0 {
			continue
		}
		// The nearest, then the one most in line with the focused pane's
		// center.
		px, py := r.X+r.W/2, r.Y+r.H/2
		off := px - cx
		if dx != 0 {
			off = py - cy
		}
		score := dist*4 + abs(off)
		if score < bestScore {
			best, bestScore = p, score
		}
	}
	if best != nil {
		t.setFocus(best)
		a.focusReq = best
	}
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// resizeFocused moves the nearest divider of the focused pane on the
// axis of dx, dy.
func (a *App) resizeFocused(dx, dy int) {
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	vertical := dy != 0
	if t.Focus.Kind == paneBrowser || t.Focus.Node == nil {
		if !vertical {
			t.BrowserRatio = min(max(t.BrowserRatio+0.05*float32(dx), 0.1), 0.6)
			a.changed()
		}
		return
	}
	for n := t.Focus.Node; n.Parent != nil; n = n.Parent {
		p := n.Parent
		if p.Vertical != vertical {
			continue
		}
		step := float32(0.05)
		if dx < 0 || dy < 0 {
			step = -step
		}
		p.Ratio = min(max(p.Ratio+step, 0.1), 0.9)
		a.changed()
		return
	}
}

// equalize gives every split of the tab equal shares, by the panes on
// either side.
func (a *App) equalize() {
	t := a.tab()
	if t == nil {
		return
	}
	var walk func(n *Node) (cols, rows int)
	walk = func(n *Node) (int, int) {
		if n.Pane != nil {
			return 1, 1
		}
		ac, ar := walk(n.A)
		bc, br := walk(n.B)
		if n.Vertical {
			n.Ratio = float32(ar) / float32(ar+br)
			return max(ac, bc), ar + br
		}
		n.Ratio = float32(ac) / float32(ac+bc)
		return ac + bc, max(ar, br)
	}
	walk(t.Root)
	a.changed()
}

func (a *App) toggleZoom() {
	// The file popup, while it shows: it fills the window, or not.
	if pk := a.peek; pk != nil {
		pk.big = !pk.big
		pk.view.keys = true
		a.changed()
		return
	}
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	if t.Zoom != nil {
		t.Zoom = nil
	} else if len(t.panes()) > 1 {
		t.Zoom = t.Focus
	}
	a.focusReq = t.Focus
	a.changed()
}

// label returns how a pane names itself: its program, or the title the
// program set, and the directory it works in.
func (p *Pane) label() (name, detail string) {
	switch p.Kind {
	case paneBrowser:
		return "files", shortDir(p.files.root)
	case paneEditor:
		return p.edit.label()
	case paneWeb:
		return p.web.label()
	}
	if in := p.info; in.Port != "" {
		// A serial port's session: the port, and how it is.
		name = filepath.Base(in.Port)
		switch in.PortState {
		case "open":
			return name, serialLine
		case "waiting":
			return name, "waiting for the port"
		case "released":
			return name, "released"
		case "busy":
			return name, "in use by another host"
		case "failed":
			return name, "can't open"
		}
		return name, "opening"
	}
	if plainHost != "" {
		// The session is ssh to the host, from a folder of this
		// machine's: the title the host's shell set, else the host.
		if t := strings.TrimSpace(p.title); t != "" {
			return t, ""
		}
		return "ssh", plainHost
	}
	in := p.info
	prog := programOf(in.Program)
	dir := shortDir(in.Dir)
	if in.Program == "" {
		return in.Shell, shortDir(p.startDir)
	}
	if in.Idle || prog.Shell {
		name := in.Program
		if name == "" {
			name = in.Shell
		}
		return name, dir
	}
	if t := strings.TrimSpace(p.title); t != "" && !titleOfShell(t, in) {
		return t, ""
	}
	name = prog.Name
	if name == "ssh" || in.Program == "ssh" {
		if host := sshHost(in.Args); host != "" {
			return "SSH", host
		}
	}
	return name, dir
}

// titleOfShell tells a title a shell set, naming the program or the
// directory, from one a program set of its own.
func titleOfShell(title string, in rex.SessionInfo) bool {
	l := strings.ToLower(title)
	for _, w := range []string{strings.ToLower(in.Program), strings.ToLower(in.Shell)} {
		// Windows's consoles title themselves with the shell's file:
		// "C:\WINDOWS\system32\cmd.exe - ping".
		if w != "" && (strings.HasPrefix(l, w) || strings.Contains(l, `\`+w+".exe")) {
			return true
		}
	}
	if home := hostHome; strings.Contains(title, "~") || (home != "" && strings.Contains(title, home)) {
		return true
	}
	return strings.Contains(title, "@") && strings.Contains(title, ":")
}

func sshHost(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if len(a) == 2 && strings.Contains("bcDEeFIiJLlmOopQRSWw", a[1:]) {
				i++
			}
			continue
		}
		return a
	}
	return ""
}

// shortDir shows a directory as shells do, from ~, and only its last
// parts when it is deep.
func shortDir(d string) string {
	if d == "" {
		return ""
	}
	sep := "/"
	if hostGOOS == "windows" {
		sep = `\`
	}
	if home := hostHome; home != "" {
		if samePath(d, home) {
			return "~"
		}
		if len(d) > len(home) && samePath(d[:len(home)], home) && d[len(home)] == sep[0] {
			d = "~" + d[len(home):]
		}
	}
	parts := strings.Split(d, sep)
	if len(parts) > 5 || len(d) > 48 && len(parts) > 3 {
		return "…" + sep + strings.Join(parts[len(parts)-2:], sep)
	}
	return d
}

// samePath reports whether two paths are the same, without case on a
// Windows server.
func samePath(a, b string) bool {
	if hostGOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// tabLabel names a tab: its name, or its focused pane's.
func (t *Tab) label() (name, detail string) {
	if t.Name != "" {
		return t.Name, ""
	}
	if t.Kind == paneEditor && t.Browser != nil {
		return baseName(t.Browser.files.root), ""
	}
	if t.Focus == nil {
		return "Shell", ""
	}
	return t.Focus.label()
}

// The saved layout: the tabs, their splits and the sessions of their
// panes, which the server keeps, and the app restores when it starts.
type savedLayout struct {
	Active int        `json:"active"`
	Tabs   []savedTab `json:"tabs"`
}

type savedTab struct {
	// Kind is "" for a terminal tab, "editor" for a tab of editors with
	// Browser, its file browser. A terminal tab's Browser is its file
	// panel, which shows when Files says so.
	Kind    string        `json:"kind,omitempty"`
	Name    string        `json:"name,omitempty"`
	Browser *savedBrowser `json:"browser,omitempty"`
	Files   bool          `json:"files,omitempty"`
	Root    *savedNode    `json:"root"`
	// Focus is the focused pane's place among the tree's panes, -1 for
	// the file browser.
	Focus int  `json:"focus"`
	Zoom  bool `json:"zoom,omitempty"`
}

type savedBrowser struct {
	Root   string   `json:"root"`
	Ratio  float32  `json:"ratio,omitempty"`
	Open   []string `json:"open,omitempty"`
	Hidden bool     `json:"hidden,omitempty"`
	// Pinned is a file panel's root that stays as the terminal's folder
	// changes.
	Pinned bool `json:"pinned,omitempty"`
}

type savedNode struct {
	SID      string     `json:"sid,omitempty"`
	Dir      string     `json:"dir,omitempty"`
	Cols     int        `json:"cols,omitempty"`
	Rows     int        `json:"rows,omitempty"`
	// Path and Mode are an editor pane's file and "editor" or "changes".
	Path     string     `json:"path,omitempty"`
	Mode     string     `json:"mode,omitempty"`
	// Web is a browser pane's address: one the user opened, as those a
	// program opened close with the window.
	Web      string     `json:"web,omitempty"`
	// Term is a terminal of an editor tab, whose panes are otherwise
	// editors.
	Term     bool       `json:"term,omitempty"`
	Vertical bool       `json:"vertical,omitempty"`
	Ratio    float32    `json:"ratio,omitempty"`
	A        *savedNode `json:"a,omitempty"`
	B        *savedNode `json:"b,omitempty"`
}

func (a *App) snapshot() savedLayout {
	l := savedLayout{Active: a.active}
	var save func(n *Node) *savedNode
	save = func(n *Node) *savedNode {
		if p := n.Pane; p != nil {
			if p.Kind == paneEditor {
				return &savedNode{Path: p.edit.path, Mode: p.edit.mode}
			}
			if p.Kind == paneWeb {
				p.web.mu.Lock()
				defer p.web.mu.Unlock()
				if p.web.owner != "" || p.web.url == "" || p.web.chrome != nil {
					return nil
				}
				return &savedNode{Web: p.web.url}
			}
			s := &savedNode{SID: p.SID, Dir: p.info.Dir, Term: p.Tab.Kind == paneEditor}
			if s.Dir == "" {
				s.Dir = p.startDir
			}
			if p.term != nil {
				s.Cols, s.Rows = p.term.Size()
			}
			return s
		}
		// A side that saves nothing, a program's page, leaves the other.
		sa, sb := save(n.A), save(n.B)
		if sa == nil || sb == nil {
			return cmp.Or(sa, sb)
		}
		return &savedNode{Vertical: n.Vertical, Ratio: n.Ratio, A: sa, B: sb}
	}
	for i, t := range a.tabs {
		st := savedTab{Name: t.Name, Root: save(t.Root), Zoom: t.Zoom != nil}
		if st.Root == nil {
			// A tab of programs' pages only, which close with the window.
			if i < a.active {
				l.Active--
			}
			continue
		}
		st.Focus = max(slices.Index(t.panes(), t.Focus), 0)
		if t.Browser != nil {
			if t.Kind == paneEditor {
				st.Kind = "editor"
			}
			st.Browser, st.Files = t.Browser.files.saved(t.BrowserRatio), t.FilesOpen
			if t.Focus == t.Browser && t.showsFiles() {
				st.Focus = -1
			}
		}
		l.Tabs = append(l.Tabs, st)
	}
	return l
}

// changed notes that the layout changed, to save it soon.
func (a *App) changed() { a.saveDue = true }

// save sends the layout to the server, which keeps it on disk.
func (a *App) save() {
	a.saveDue = false
	if a.client == nil {
		return
	}
	b, err := json.Marshal(a.snapshot())
	if err != nil || string(b) == a.lastSnapshot {
		return
	}
	a.lastSnapshot = string(b)
	a.lastSave = time.Now()
	c := a.client
	go c.Set("layout", b)
}

// restore opens the tabs of the saved layout, attaching to the sessions
// the server still has and starting new ones in place of those it lost.
func (a *App) restore() bool {
	raw, err := a.client.Get("layout")
	if err != nil || len(raw) == 0 {
		return false
	}
	var l savedLayout
	if json.Unmarshal(raw, &l) != nil || len(l.Tabs) == 0 {
		return false
	}
	live := map[string]rex.SessionInfo{}
	if infos, err := a.client.List(); err == nil {
		for _, in := range infos {
			if !in.Exited {
				live[in.ID] = in
			}
		}
	}
	resumes := a.takeResumes(&l, live)
	used := map[string]bool{}
	var load func(s *savedNode, t *Tab, parent *Node) *Node
	load = func(s *savedNode, t *Tab, parent *Node) *Node {
		n := &Node{ID: a.id(), Parent: parent}
		if s.A == nil || s.B == nil {
			var p *Pane
			switch {
			case s.Web != "":
				if p = a.newWebPane(s.Web); p != nil {
					a.registerWeb(p)
					break
				}
				p = a.newPane(hostHome, 80, 24)
			case t.Kind == paneEditor && !s.Term || s.Path != "":
				// An editor: of an editor tab, or a file kept beside a
				// terminal (Keep in the file popup).
				p = a.newEditorPane(s.Path)
				if s.Mode == modeChanges || s.Mode == modePreview || s.Mode == modeNative {
					p.edit.mode = s.Mode
				}
				if viewable(s.Path) != "" {
					p.edit.mode = modeView
				}
			default:
				if in, ok := live[s.SID]; ok && !used[s.SID] {
					used[s.SID] = true
					p = &Pane{ID: a.id(), SID: s.SID, info: in, startDir: s.Dir}
					a.attach(p, in.Cols, in.Rows)
				} else {
					cmd, has := resumes[s.SID]
					delete(resumes, s.SID)
					switch {
					case has && a.resumeWithoutAsking(cmd):
						p = a.startPane(s.Dir, s.Cols, s.Rows, &cmd)
					default:
						p = a.newPane(s.Dir, s.Cols, s.Rows)
						if has && a.eff.Shell.Resume != "never" {
							a.resumeOffers = append(a.resumeOffers, resumeOffer{pane: p, cmd: cmd})
						}
					}
					p.restored = true
				}
			}
			p.Tab, p.Node = t, n
			n.Pane = p
			return n
		}
		n.Vertical, n.Ratio = s.Vertical, min(max(s.Ratio, 0.05), 0.95)
		n.A, n.B = load(s.A, t, n), load(s.B, t, n)
		return n
	}
	for _, st := range l.Tabs {
		if st.Root == nil {
			continue
		}
		t := &Tab{ID: a.id(), Name: st.Name}
		if st.Kind == "editor" {
			t.Kind = paneEditor
			b := st.Browser
			if b == nil {
				b = &savedBrowser{Root: hostHome}
			}
			t.Browser = a.newBrowserPane(t, b)
			t.BrowserRatio = b.Ratio
		} else if b := st.Browser; b != nil {
			t.Browser = a.newBrowserPane(t, b)
			t.BrowserRatio, t.FilesOpen = b.Ratio, st.Files
		}
		t.Root = load(st.Root, t, nil)
		ps := t.panes()
		for _, p := range ps {
			t.setFocus(p)
		}
		if st.Focus < 0 && t.showsFiles() {
			t.setFocus(t.Browser)
		} else {
			t.setFocus(ps[min(max(st.Focus, 0), len(ps)-1)])
		}
		if st.Zoom && len(ps) > 1 {
			t.Zoom = t.Focus
		}
		a.tabs = append(a.tabs, t)
	}
	// Sessions no tab shows, as those of another window that crashed,
	// get a tab of their own rather than running unseen.
	for _, in := range sortedInfos(live) {
		if used[in.ID] {
			continue
		}
		t := &Tab{ID: a.id()}
		p := &Pane{ID: a.id(), SID: in.ID, info: in, startDir: in.Dir}
		a.attach(p, in.Cols, in.Rows)
		t.Root = &Node{ID: a.id(), Pane: p}
		p.Tab, p.Node = t, t.Root
		t.setFocus(p)
		a.tabs = append(a.tabs, t)
	}
	if len(a.tabs) == 0 {
		return false
	}
	a.active = min(max(l.Active, 0), len(a.tabs)-1)
	a.adoptKeptEdits()
	a.focusReq = a.tab().Focus
	return true
}

func sortedInfos(m map[string]rex.SessionInfo) []rex.SessionInfo {
	out := make([]rex.SessionInfo, 0, len(m))
	for _, in := range m {
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b rex.SessionInfo) int { return a.Created.Compare(b.Created) })
	return out
}

// poll asks the server what runs in each session when it tells of a
// change, and every ten seconds in case, until the window closes; and
// hands the server's other events to the tabs.
func (a *App) poll(win *mygo.Window, client *rex.Client) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	// Events come in bursts; a list is asked at most every 100 ms.
	var listDue <-chan time.Time
	list := func() {
		listDue = nil
		infos, err := client.List()
		if err != nil {
			return
		}
		byID := make(map[string]rex.SessionInfo, len(infos))
		for _, in := range infos {
			byID[in.ID] = in
		}
		win.Update(func() {
			if a.win == win {
				a.apply(byID)
			}
		})
	}
	list()
	for {
		select {
		case <-client.Closed():
			// The tabs stay until the window connects again, which shows
			// them as the server has them then.
			win.Update(func() {
				if a.quitting || a.client != client {
					return
				}
				a.logConn("lost the connection to " + a.bind.label())
				a.lostAt = time.Now()
				a.startConnecting(win, a.bind, "Lost the connection to "+a.bind.label()+" — reconnecting…")
			})
			return
		case <-tick.C:
			list()
		case <-listDue:
			list()
		case ev := <-client.Events:
			switch ev.Event {
			case "sessions":
				if listDue == nil {
					listDue = time.After(100 * time.Millisecond)
				}
			case "changed":
				win.Update(func() {
					if a.win == win && a.client == client {
						a.dirChanged(ev.Path)
					}
				})
			case "bell":
				win.Update(func() {
					if a.win == win && a.client == client {
						a.sessionBell(ev.Path)
					}
				})
			case "notify":
				var n rex.Notice
				json.Unmarshal(ev.Data, &n)
				win.Update(func() {
					if a.win == win && a.client == client {
						a.sessionNotice(ev.Path, n)
					}
				})
			case "browser":
				var call rex.BrowserCall
				if json.Unmarshal(ev.Data, &call) != nil {
					break
				}
				win.Update(func() {
					if a.win == win && a.client == client {
						a.browserCall(client, call)
					} else {
						go client.BrowserAnswer(rex.BrowserAnswer{Req: call.Req, Skip: true})
					}
				})
			}
		}
	}
}

// sessionBell takes the bell a session's program rang, in the panes of
// this window that show it.
func (a *App) sessionBell(sid string) {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.SID == sid && !p.closed {
				a.ring(p)
			}
		}
	}
}

// sessionNotice shows the desktop notification a session's program sent,
// when a pane of this window shows the session.
func (a *App) sessionNotice(sid string, n rex.Notice) {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.SID == sid && !p.closed {
				if n.Title == "" {
					n.Title = "GoRex"
				}
				a.notify(n.Title, n.Body)
				return
			}
		}
	}
}

// apply takes what the server said of the sessions.
func (a *App) apply(byID map[string]rex.SessionInfo) {
	for ti, t := range a.tabs {
		for _, p := range t.panes() {
			in, ok := byID[p.SID]
			if !ok {
				continue
			}
			was := p.info
			p.info = in
			seen := ti == a.active && t.Focus == p && a.focusedWin
			a.statusNotice(p, was.Status, in.Status, seen, in.Dir)
			// A program that ran a while and finished out of sight
			// asks for attention.
			if !was.Idle && was.Program != "" && in.Idle && was.Program != in.Program {
				if !seen && is(a.eff.General.Attention) {
					p.attention = true
				}
				ran := time.Since(was.LastInput)
				if !a.focusedWin && is(a.eff.General.Notify) && ran > time.Duration(a.eff.General.NotifyAfter)*time.Second {
					a.notify(programOf(was.Program).Name+" finished", "in "+shortDir(in.Dir))
				}
			}
			if was.Dir != in.Dir {
				a.changed()
			}
		}
	}
	if a.saveDue && time.Since(a.lastSave) > time.Second {
		a.save()
	}
}

// laterService queues a menu action without keeping a build context.
func (a *App) laterService(fn func()) { a.post(fn); a.services.Invalidate() }
