package web

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"zeeho-cast-server/internal/media"
)

const (
	// videoQueueCap is the bounded per-client video frame channel capacity.
	// Absorbs short Wi-Fi/TCP bursts without breaking H.264 P-frame reference chains,
	// while still bounding memory and dropping lagged GOPs cleanly on slow consumers.
	videoQueueCap = 24
	// ctrlQueueCap is the bounded per-client control/metrics/pong channel capacity.
	ctrlQueueCap = 32
	// wsWriteTimeout caps slow/wedged socket writes so dead tabs clean up promptly.
	wsWriteTimeout = 10 * time.Second
)

type wsMessage struct {
	msgType         int
	payload         []byte
	recoveryPayload []byte // optional SPS+PPS+IDR with FlagStreamReset used when recovering a lagged client
	isIDR           bool
	droppable       bool // metrics ticks can be dropped silently when ctrlCh is full
}

// Client represents a single connected WebSocket tab/consumer.
type Client struct {
	conn    *websocket.Conn
	videoCh chan wsMessage
	ctrlCh  chan wsMessage
	done    chan struct{}
	once    sync.Once

	videoMu       sync.Mutex
	waitIDR       bool // set after dropping a non-IDR frame so broken P-frames are skipped until next IDR
	droppedFrames atomic.Uint64
}

// NewClient wraps a WebSocket connection with bounded non-blocking send queues.
// conn may be nil in pure unit tests that inspect channel delivery directly.
func NewClient(conn *websocket.Conn) *Client {
	return &Client{
		conn:    conn,
		videoCh: make(chan wsMessage, videoQueueCap),
		ctrlCh:  make(chan wsMessage, ctrlQueueCap),
		done:    make(chan struct{}),
	}
}

// Close terminates the client's queues and closes the underlying connection once.
func (c *Client) Close() {
	c.once.Do(func() {
		close(c.done)
		if c.conn != nil {
			_ = c.conn.Close()
		}
	})
}

// DroppedFrames returns how many video frames were dropped for this slow client.
func (c *Client) DroppedFrames() uint64 { return c.droppedFrames.Load() }

// sendVideo delivers an immutable binary video AU without blocking.
// When the bounded queue overflows on a slow consumer:
//   - Non-IDR frames set waitIDR=true and drop the rest of the broken GOP so the
//     browser never decodes P-frames with missing H.264 reference pictures.
//   - The next IDR drains any stale queued frames, clears waitIDR, and delivers
//     the self-contained SPS+PPS+IDR recovery frame (with FlagStreamReset).
func (c *Client) sendVideo(msg wsMessage) bool {
	c.videoMu.Lock()
	defer c.videoMu.Unlock()

	select {
	case <-c.done:
		return false
	default:
	}

	if !msg.isIDR {
		if c.waitIDR {
			c.droppedFrames.Add(1)
			return false
		}
		select {
		case c.videoCh <- msg:
			return true
		case <-c.done:
			return false
		default:
			c.waitIDR = true
			c.droppedFrames.Add(1)
			return false
		}
	}

	// IDR frame: if client was waiting for IDR recovery, drain any stale backlog
	// and deliver the recovery payload (SPS+PPS+IDR + FlagStreamReset).
	if c.waitIDR {
		c.waitIDR = false
		c.drainVideoLocked()
		out := msg
		if len(msg.recoveryPayload) > 0 {
			out.payload = msg.recoveryPayload
		}
		return c.enqueueVideoLocked(out)
	}

	select {
	case c.videoCh <- msg:
		return true
	case <-c.done:
		return false
	default:
	}

	// Queue was full when a fresh IDR arrived: drain stale lagged frames and jump
	// straight to the self-contained recovery IDR.
	c.drainVideoLocked()
	out := msg
	if len(msg.recoveryPayload) > 0 {
		out.payload = msg.recoveryPayload
	}
	return c.enqueueVideoLocked(out)
}

func (c *Client) drainVideoLocked() {
	for {
		select {
		case <-c.videoCh:
			c.droppedFrames.Add(1)
		default:
			return
		}
	}
}

func (c *Client) enqueueVideoLocked(msg wsMessage) bool {
	select {
	case c.videoCh <- msg:
		return true
	case <-c.done:
		return false
	default:
		c.waitIDR = true
		c.droppedFrames.Add(1)
		return false
	}
}

// sendCtrl delivers a control/state/metrics/pong message without blocking.
func (c *Client) sendCtrl(msg wsMessage) bool {
	select {
	case <-c.done:
		return false
	default:
	}

	select {
	case c.ctrlCh <- msg:
		return true
	case <-c.done:
		return false
	default:
	}

	if msg.droppable {
		return false
	}
	// Evict one older queued control/metrics item so fresh state/pong/error wins.
	select {
	case <-c.ctrlCh:
	default:
	}
	select {
	case c.ctrlCh <- msg:
		return true
	case <-c.done:
		return false
	default:
		return false
	}
}

// SendText enqueues a UTF-8 JSON TextMessage to this client.
func (c *Client) SendText(payload []byte) bool {
	return c.sendCtrl(wsMessage{msgType: websocket.TextMessage, payload: payload})
}

// SendBinaryCtrl enqueues a high-priority binary control message (e.g. Pong 0x12).
func (c *Client) SendBinaryCtrl(payload []byte) bool {
	return c.sendCtrl(wsMessage{msgType: websocket.BinaryMessage, payload: payload})
}

// writePump is the sole writer goroutine for c.conn (gorilla/websocket requires
// at most one concurrent writer). Control/pong messages take priority over video.
func (c *Client) writePump() {
	defer c.Close()
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.ctrlCh:
			if err := c.writeOne(msg); err != nil {
				return
			}
			continue
		default:
		}

		select {
		case <-c.done:
			return
		case msg := <-c.ctrlCh:
			if err := c.writeOne(msg); err != nil {
				return
			}
		case msg := <-c.videoCh:
			if err := c.writeOne(msg); err != nil {
				return
			}
		}
	}
}

func (c *Client) writeOne(msg wsMessage) error {
	if c.conn == nil {
		return nil
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return c.conn.WriteMessage(msg.msgType, msg.payload)
}

// Hub performs zero-blocking fan-out of H.264 Access Units, compact metrics, and
// JSON state transitions to all connected WebSocket clients. It tracks monotonic
// sessionEpoch and caches the latest SPS/PPS + IDR AU for instant new-tab paint.
type Hub struct {
	mu           sync.Mutex
	clients      map[*Client]struct{}
	seq          uint32
	sessionEpoch uint64
	pendingReset bool

	// Cached Annex-B parameter sets (with 4B start code) and latest complete
	// instant-paint IDR MsgVideoAU frame (containing SPS+PPS+IDR when available).
	cachedSPS []byte
	cachedPPS []byte
	cachedIDR []byte
}

// NewHub constructs an empty Hub.
func NewHub() *Hub {
	return &Hub{
		clients: make(map[*Client]struct{}),
	}
}

// Register adds a client and immediately replays the cached SPS/PPS+IDR frame
// (if an active stream has produced one) so newly-opened/refreshed tabs render
// without waiting for the next keyframe interval.
func (h *Hub) Register(c *Client) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	cached := h.cachedIDR
	h.mu.Unlock()

	if len(cached) > 0 {
		c.sendVideo(wsMessage{
			msgType: websocket.BinaryMessage,
			payload: cached,
			isIDR:   true,
		})
	}
}

// ReplayKey sends the cached SPS/PPS+IDR instant-paint frame to a single client
// (e.g. when a browser tab returns from standalone Demo mode to an already-active
// HU/Loopback stream). Returns true if a cached keyframe was queued.
func (h *Hub) ReplayKey(c *Client) bool {
	if c == nil {
		return false
	}
	h.mu.Lock()
	cached := h.cachedIDR
	h.mu.Unlock()
	if len(cached) == 0 {
		return false
	}
	return c.sendVideo(wsMessage{
		msgType: websocket.BinaryMessage,
		payload: cached,
		isIDR:   true,
	})
}

// Unregister removes a client and closes its send channels.
func (h *Hub) Unregister(c *Client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	c.Close()
}

// CloseAll disconnects every registered client (used during graceful shutdown).
func (h *Hub) CloseAll() {
	h.mu.Lock()
	list := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		list = append(list, c)
	}
	h.clients = make(map[*Client]struct{})
	h.mu.Unlock()

	for _, c := range list {
		c.Close()
	}
}

// ClientCount returns the current number of active WebSocket clients.
func (h *Hub) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// SessionEpoch returns the monotonic count of Mirror Data streams started.
func (h *Hub) SessionEpoch() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessionEpoch
}

// BeginStream advances sessionEpoch, arms FlagStreamReset for the first AU of
// the new session, and clears any cached parameter sets / IDR from prior streams.
func (h *Hub) BeginStream() uint64 {
	h.mu.Lock()
	h.sessionEpoch++
	epoch := h.sessionEpoch
	h.pendingReset = true
	h.cachedSPS = nil
	h.cachedPPS = nil
	h.cachedIDR = nil
	h.mu.Unlock()
	return epoch
}

// ClearCache wipes cached SPS/PPS and IDR frames (called on stream end, stop, or
// reset so reconnecting tabs never paint stale frames from a dead session).
func (h *Hub) ClearCache() {
	h.mu.Lock()
	h.cachedSPS = nil
	h.cachedPPS = nil
	h.cachedIDR = nil
	h.pendingReset = true
	h.mu.Unlock()
}

// BroadcastFrame packs an Annex-B H.264 Access Unit ONCE into an immutable
// MsgVideoAU binary frame, updates the SPS/PPS + IDR instant-paint cache, and
// fans out non-blockingly to every registered client.
func (h *Hub) BroadcastFrame(au []byte, tsUs int64, isIDR bool, loopback bool) {
	if len(au) == 0 {
		return
	}

	// Scan NALs once (zero-copy views) to track SPS/PPS/IDR presence.
	nals := media.SplitNALs(au)
	var spsNAL, ppsNAL []byte
	hasSPS, hasPPS, hasIDR := false, false, isIDR
	for _, nal := range nals {
		switch nal.Type {
		case media.NALSPS:
			hasSPS = true
			spsNAL = wrapAnnexB4(nal.Body)
		case media.NALPPS:
			hasPPS = true
			ppsNAL = wrapAnnexB4(nal.Body)
		case media.NALSliceIDR:
			hasIDR = true
		}
	}

	h.mu.Lock()
	if h.sessionEpoch == 0 {
		h.sessionEpoch = 1
		h.pendingReset = true
	}
	if spsNAL != nil {
		h.cachedSPS = spsNAL
	}
	if ppsNAL != nil {
		h.cachedPPS = ppsNAL
	}

	var flags byte
	if hasIDR {
		flags |= FlagIDR
	}
	if h.pendingReset {
		flags |= FlagStreamReset
		h.pendingReset = false
	}
	if loopback {
		flags |= FlagLoopback
	}

	h.seq++
	seq := h.seq
	frame := EncodeVideoAU(flags, seq, tsUs, au)

	var recoveryFrame []byte
	if hasIDR {
		cachedPayload := au
		if (!hasSPS && len(h.cachedSPS) > 0) || (!hasPPS && len(h.cachedPPS) > 0) {
			extra := 0
			if !hasSPS {
				extra += len(h.cachedSPS)
			}
			if !hasPPS {
				extra += len(h.cachedPPS)
			}
			buf := make([]byte, 0, extra+len(au))
			if !hasSPS && len(h.cachedSPS) > 0 {
				buf = append(buf, h.cachedSPS...)
			}
			if !hasPPS && len(h.cachedPPS) > 0 {
				buf = append(buf, h.cachedPPS...)
			}
			buf = append(buf, au...)
			cachedPayload = buf
		}
		cacheFlags := FlagIDR | FlagStreamReset
		if loopback {
			cacheFlags |= FlagLoopback
		}
		h.cachedIDR = EncodeVideoAU(cacheFlags, seq, tsUs, cachedPayload)
		recoveryFrame = h.cachedIDR
	}

	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()

	msg := wsMessage{
		msgType:         websocket.BinaryMessage,
		payload:         frame,
		recoveryPayload: recoveryFrame,
		isIDR:           hasIDR,
	}
	for _, c := range clients {
		c.sendVideo(msg)
	}
}

// BroadcastText sends an immutable JSON TextMessage to all connected clients.
func (h *Hub) BroadcastText(payload []byte) {
	if len(payload) == 0 {
		return
	}
	h.mu.Lock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()

	msg := wsMessage{msgType: websocket.TextMessage, payload: payload}
	for _, c := range clients {
		c.sendCtrl(msg)
	}
}

// BroadcastDroppableText sends a low-priority JSON TextMessage (e.g. batched
// bridge logs) that drops silently when a client's control queue is full,
// ensuring logs never delay state updates, pongs, or video frames.
func (h *Hub) BroadcastDroppableText(payload []byte) {
	if len(payload) == 0 {
		return
	}
	h.mu.Lock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()

	msg := wsMessage{
		msgType:   websocket.TextMessage,
		payload:   payload,
		droppable: true,
	}
	for _, c := range clients {
		c.sendCtrl(msg)
	}
}

// BroadcastMetrics sends an immutable 48B MsgMetrics (0x02) binary frame to all
// connected clients, dropping silently for any client whose queue is full.
func (h *Hub) BroadcastMetrics(payload []byte) {
	if len(payload) == 0 {
		return
	}
	h.mu.Lock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()

	msg := wsMessage{
		msgType:   websocket.BinaryMessage,
		payload:   payload,
		droppable: true,
	}
	for _, c := range clients {
		c.sendCtrl(msg)
	}
}

func wrapAnnexB4(body []byte) []byte {
	out := make([]byte, 4+len(body))
	out[3] = 1
	copy(out[4:], body)
	return out
}
