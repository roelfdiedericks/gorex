package chromehub

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"
)

// ErrNotRunning is Dial's error when no hub serves the profile: Chrome
// does not have the profile open, or the extension is not loaded in it.
var ErrNotRunning = errors.New("chromehub: no hub serves the profile")

// Event is an event of a tab the window owns, or of which tab a Chrome
// window shows ("active"): a DevTools event, by its method, with its
// params; "tab", the tab's address, title or loading changed; "removed",
// the tab closed; "detached", Chrome's debugger left it, for reason.
type Event struct {
	Event    string          `json:"event"`
	TabID    int             `json:"tabId"`
	WindowID int             `json:"windowId"`
	Params   json.RawMessage `json:"params"`
	URL      string          `json:"url"`
	Title    string          `json:"title"`
	Status   string          `json:"status"`
	Reason   string          `json:"reason"`
}

// Conn is a window's connection to the hub of a Chrome profile.
type Conn struct {
	c       net.Conn
	events  func(Event)
	done    chan struct{}
	wmu     sync.Mutex
	mu      sync.Mutex
	next    int64
	pending map[int64]chan answer
}

type answer struct {
	Result json.RawMessage `json:"result"`
	Error  *string         `json:"error"`
}

// Dial connects to the hub of the Chrome profile in folder profile,
// which calls events with the events of the window's tabs, on the
// connection's own goroutine.
func Dial(profile string, events func(Event)) (*Conn, error) {
	c, err := net.DialTimeout("unix", SocketPath(profile), 2*time.Second)
	if err != nil {
		return nil, ErrNotRunning
	}
	return newConn(c, events)
}

// newConn says hello to the hub over c.
func newConn(c net.Conn, events func(Event)) (*Conn, error) {
	conn := &Conn{c: c, events: events, done: make(chan struct{}), pending: map[int64]chan answer{}}
	go conn.read()
	if _, err := conn.Call("hello", map[string]any{"version": Version}, 5*time.Second); err != nil {
		c.Close()
		return nil, err
	}
	return conn, nil
}

func (c *Conn) read() {
	defer close(c.done)
	sc := bufio.NewScanner(c.c)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var m struct {
			ID *int64 `json:"id"`
			answer
		}
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.ID != nil {
			c.mu.Lock()
			ch := c.pending[*m.ID]
			delete(c.pending, *m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m.answer
			}
			continue
		}
		var e Event
		if json.Unmarshal(line, &e) == nil && e.Event != "" && c.events != nil {
			c.events(e)
		}
	}
	c.mu.Lock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
	c.mu.Unlock()
}

// Call makes the request op with fields, and waits up to timeout for its
// result.
func (c *Conn) Call(op string, fields map[string]any, timeout time.Duration) (json.RawMessage, error) {
	ch := make(chan answer, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.pending[id] = ch
	c.mu.Unlock()
	m := map[string]any{"id": id, "op": op}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	c.wmu.Lock()
	_, err = c.c.Write(append(b, '\n'))
	c.wmu.Unlock()
	if err != nil {
		return nil, errors.New("GoRex lost its connection to Chrome")
	}
	select {
	case a, ok := <-ch:
		if !ok {
			return nil, errors.New("GoRex lost its connection to Chrome")
		}
		if a.Error != nil {
			return nil, errors.New(*a.Error)
		}
		return a.Result, nil
	case <-time.After(timeout):
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, errors.New("Chrome did not answer in time")
	}
}

// Done is closed when the connection ends: Chrome closed the profile, or
// quit.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close ends the connection; the hub closes the window's tabs.
func (c *Conn) Close() { c.c.Close() }
