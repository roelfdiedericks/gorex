package main

import (
	"container/list"
	"strings"

	"github.com/egoist/mygo/ui"
)

const (
	tspBlobBytes    = 64 << 20 // as much as a session keeps
	tspBlobSources  = 1024
	tspBlobPictures = 128
)

// A session sends each hash only once per attach. Keep the source after
// discarding its picture so a scroll back can decode it again. The two
// limits share a recency order: drawing a picture also uses its source.
// Only the UI thread changes the cache.
type tspBlobCache struct {
	byID    map[string]*tspBlobEntry
	order   list.List // most recently used first
	bytes   int
	decoded int
	pixels  int64
	rev     uint64
	busy    *tspBlobEntry
}

type tspBlobEntry struct {
	id     string
	elem   *list.Element
	data   []byte
	svg    bool
	dark   bool
	pic    ui.ImageSource
	w, h   float32 // kept even when the picture no longer fits
	reason string  // permanent failure, not a request to try again
	frame  uint64
	rev    uint64
}

// tspStoreBlob takes ownership of the stream's bytes. A second attach
// may send the very same source, including while it is being decoded.
func (a *App) tspStoreBlob(id, mime string, data []byte) {
	c := &a.tspBlobs
	if b := c.byID[id]; b != nil {
		c.order.MoveToFront(b.elem)
		return
	}
	kind, _, _ := strings.Cut(mime, ";")
	b := &tspBlobEntry{id: id, svg: strings.EqualFold(strings.TrimSpace(kind), "image/svg+xml")}
	switch {
	case b.svg && len(data) > mediaSVGMax:
		b.reason = "SVG larger than 512 KiB"
	case len(data) > tspBlobBytes:
		b.reason = "Image larger than 64 MiB"
	case len(data) == 0:
		b.reason = "Empty image"
	default:
		b.data = data
	}
	if !a.tspBlobRoom(b, true) {
		return
	}
	if c.byID == nil {
		c.byID = make(map[string]*tspBlobEntry)
	}
	c.byID[id] = b
	b.elem = c.order.PushFront(b)
	c.bytes += len(b.data)
	c.changed(b)
}

// tspBlobRev is a measurement dependency, not a use of the picture.
func (a *App) tspBlobRev(id string) uint64 {
	if b := a.tspBlobs.byID[id]; b != nil {
		return b.rev
	}
	return 0
}

func (c *tspBlobCache) changed(b *tspBlobEntry) {
	c.rev++
	b.rev = c.rev
}

func (b *tspBlobEntry) pixels() int64 {
	if b.svg {
		return 0 // vector, no bitmap to keep
	}
	return int64(b.w) * int64(b.h)
}

func (c *tspBlobCache) dropPicture(b *tspBlobEntry) {
	c.pixels -= b.pixels()
	c.decoded--
	b.pic = nil
	c.changed(b)
}

// tspBlobRoom admits a source by bytes, or a picture by pixels. Find
// enough room before dropping anything: an image that won't fit beside
// the visible pictures shouldn't evict the rest of the scrollback.
func (a *App) tspBlobRoom(b *tspBlobEntry, source bool) bool {
	c := &a.tspBlobs
	space, slot := mediaBudget-c.pixels-b.pixels(), c.decoded < tspBlobPictures
	if source {
		space, slot = int64(tspBlobBytes-c.bytes-len(b.data)), len(c.byID) < tspBlobSources
	} else if !b.svg && b.w == 0 {
		space-- // even the smallest bitmap needs a pixel
	}
	if slot && space >= 0 {
		return true
	}
	canDrop := func(e *tspBlobEntry) bool {
		if e.pic == nil {
			return source && e != c.busy
		}
		return e.frame != a.frame && (a.tspZoom == nil || a.tspZoom.pic != e.pic)
	}
	n := 0
	for el := c.order.Back(); el != nil; el = el.Prev() {
		e := el.Value.(*tspBlobEntry)
		if !canDrop(e) {
			continue
		}
		n++
		if source {
			space += int64(len(e.data))
		} else {
			space += e.pixels()
		}
		if space >= 0 {
			break
		}
	}
	if n == 0 || space < 0 {
		return false
	}
	if !source && b.w == 0 {
		return true // first decode: don't evict until we have a valid size
	}
	for el := c.order.Back(); n > 0; {
		e := el.Value.(*tspBlobEntry)
		el = el.Prev()
		if !canDrop(e) {
			continue
		}
		n--
		if e.pic != nil {
			c.dropPicture(e)
		}
		if source {
			c.bytes -= len(e.data)
			c.order.Remove(e.elem)
			delete(c.byID, e.id)
		}
	}
	return true
}

// tspBlob starts work only for a picture the view needs. One decode at
// a time bounds temporary pixels too. Its completion redraws the window,
// letting the next visible picture start without queuing off-screen work.
func (a *App) tspBlob(k *colors, p *Pane, id string) (pic ui.ImageSource, w, h float32, reason string) {
	c := &a.tspBlobs
	b := c.byID[id]
	if b == nil {
		return nil, 0, 0, "Image unavailable"
	}
	c.order.MoveToFront(b.elem)
	b.frame = a.frame
	if b.pic != nil && b.svg && b.dark != a.dark {
		c.dropPicture(b)
	}
	if b.pic != nil || b.reason != "" {
		return b.pic, b.w, b.h, b.reason
	}
	if c.busy == nil {
		if !a.tspBlobRoom(b, false) {
			return nil, b.w, b.h, "Image cache full"
		}
		c.busy = b
		a.tspDecodeBlob(k, p, b)
	}
	return nil, b.w, b.h, "Loading image…"
}

func (a *App) tspDecodeBlob(k *colors, p *Pane, b *tspBlobEntry) {
	stream, dark, data, svg := p.stream, a.dark, b.data, b.svg
	var palette colors
	if svg {
		palette = *k
	}
	go func() {
		var pic ui.ImageSource
		var reason string
		if svg {
			// tspSVGFor also caches by source. Give it private state: the
			// window's Markdown cache belongs to the UI thread, and this
			// picture stays in the bounded hash cache instead.
			s := (&App{dark: dark}).tspSVGFor(&palette, string(data))
			if s == nil {
				reason = "Invalid SVG"
			} else {
				pic = s.svg
			}
		} else if bm, err := mediaDecode(data); err != nil {
			reason = err.Error()
		} else {
			pic = bm
		}
		w, h := ui.ImageSize(pic)
		if pic != nil && !(w > 0 && w <= mediaSide && h > 0 && h <= mediaSide) {
			reason = "Invalid image dimensions"
		}
		a.update(func() {
			c := &a.tspBlobs
			if c.busy != b {
				return
			}
			c.busy = nil
			if p.stream != stream || svg && dark != a.dark {
				return
			}
			c.changed(b)
			if reason != "" {
				b.reason = reason
				c.bytes -= len(b.data)
				b.data = nil
				return
			}
			// Remember even a refused size: the next draw can check the
			// budget without decoding and requesting another redraw.
			b.w, b.h = w, h
			if a.tspBlobRoom(b, false) {
				b.pic, b.dark = pic, dark
				c.decoded++
				c.pixels += b.pixels()
			}
		})
	}()
}
