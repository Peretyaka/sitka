package p2p

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
)

const (
	// How long to wait for the other side before asking again.
	answerTimeout = 15 * time.Second
	// The answering side gives a fresh offer this long to arrive by itself.
	offerGrace = 3 * time.Second

	disconnectedTimeout = 5 * time.Second
	failedTimeout       = 10 * time.Second
	keepalive           = 2 * time.Second
	quiet               = 500 * time.Millisecond
	// The replaced connection still takes packets sent before the other side switched.
	overlap = 5 * time.Second
)

// While the relay is in use, a direct path is tried after these pauses; the last
// one repeats. Networks change, so a path may appear at any time.
var improveAfter = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// Config describes how this node reaches others.
type Config struct {
	Self string // own public key, hex
	// Servers returns the current STUN and TURN servers.
	Servers func() []*stun.URI
	// Web opens the relay through the web address of the server, for networks that
	// allow nothing else. It may be nil.
	Web func(context.Context) (net.Conn, error)
	// Interface names the VPN interface, which must not carry its own transport.
	Interface string
	// Avoid reports addresses routed into the VPN.
	Avoid func(netip.Addr) bool
	// Send passes a message to a peer through the coordinator. It must not block.
	Send func(peer string, payload []byte)
}

// message is exchanged between peers. The side with the lower key makes offers;
// the other one answers, or asks for a new offer. Attempts are told apart by ID.
type message struct {
	Type      string `json:"type"` // offer, answer, candidate, restart
	ID        string `json:"id"`
	Ufrag     string `json:"ufrag,omitempty"`
	Pwd       string `json:"pwd,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	// An offer to replace a working relayed connection with a direct one.
	Direct bool `json:"direct,omitempty"`
}

// Peer maintains the connection to one node.
type Peer struct {
	cfg    Config
	bind   *Bind
	ep     *endpoint
	offers bool // this side makes offers
	cancel context.CancelFunc
	done   chan struct{}
	inbox  chan message
	states chan stateChange
	online chan bool

	conn atomic.Pointer[ice.Conn]
	// The latest handshake attempted while disconnected. WireGuard would only
	// repeat it after five seconds.
	handshake atomic.Pointer[[]byte]
	heard     atomic.Bool // something arrived over the current connection
	path      atomic.Pointer[string]
}

type attempt struct {
	id       string
	agent    *ice.Agent
	conn     *ice.Conn
	answered bool
}

type stateChange struct {
	a     *attempt
	state ice.ConnectionState
}

// Add starts maintaining a connection to the peer with the given key (hex).
func (b *Bind) Add(key string, cfg Config) *Peer {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Peer{
		cfg: cfg, bind: b, ep: newEndpoint(key), offers: cfg.Self < key, cancel: cancel,
		done: make(chan struct{}), inbox: make(chan message, 64), states: make(chan stateChange), online: make(chan bool, 1),
	}
	b.mu.Lock()
	b.peers[key] = p
	b.mu.Unlock()
	go p.run(ctx)
	return p
}

// Remove closes the connection to a peer.
func (b *Bind) Remove(key string) {
	b.mu.Lock()
	p := b.peers[key]
	delete(b.peers, key)
	b.mu.Unlock()
	if p != nil {
		p.cancel()
		<-p.done
	}
}

// RemoveAll closes every connection.
func (b *Bind) RemoveAll() {
	b.Listen(0)
	b.mu.RLock()
	var keys []string
	for k := range b.peers {
		keys = append(keys, k)
	}
	b.mu.RUnlock()
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Go(func() { b.Remove(k) })
	}
	wg.Wait()
}

// SetOnline tells whether the peer can receive signals right now.
func (p *Peer) SetOnline(online bool) {
	select {
	case <-p.online: // only the latest value matters
	default:
	}
	p.online <- online
}

// Receive handles a message sent by the other side's Config.Send.
func (p *Peer) Receive(payload []byte) {
	var m message
	if json.Unmarshal(payload, &m) != nil {
		return
	}
	select {
	case p.inbox <- m:
	default:
	}
}

// Path describes the route in use: "relay", an address, or "" if disconnected.
func (p *Peer) Path() string {
	if s := p.path.Load(); s != nil {
		return *s
	}
	return ""
}

func (p *Peer) run(ctx context.Context) {
	defer close(p.done)
	var cur, better *attempt // better may replace a working relayed connection
	online := false
	retry, improve, tries := time.NewTimer(time.Hour), time.NewTimer(time.Hour), 0
	retry.Stop()
	improve.Stop()
	dropBetter := func() {
		if better != nil {
			better.agent.Close()
			better = nil
		}
	}
	drop := func() {
		dropBetter()
		if cur != nil {
			p.conn.Store(nil)
			p.path.Store(nil)
			cur.agent.Close()
			cur = nil
		}
	}
	defer drop()
	// begin replaces the current attempt with a new one.
	begin := func(id string) bool {
		drop()
		a, err := p.newAttempt(ctx, id, false)
		if err != nil {
			slog.Error("cannot prepare a connection", "err", err)
			retry.Reset(answerTimeout)
			return false
		}
		cur = a
		return true
	}
	beginBetter := func(id string) bool {
		dropBetter()
		a, err := p.newAttempt(ctx, id, true)
		if err != nil {
			slog.Error("cannot prepare a connection", "err", err)
			return false
		}
		better = a
		return true
	}
	start := func(kind string, a *attempt) {
		ufrag, pwd, err := a.agent.GetLocalUserCredentials()
		if err != nil {
			return
		}
		p.send(message{Type: kind, ID: a.id, Ufrag: ufrag, Pwd: pwd, Direct: a == better})
		if err := a.agent.GatherCandidates(); err != nil {
			slog.Error("cannot gather addresses", "err", err)
		}
	}
	find := func(id string) *attempt {
		for _, a := range []*attempt{cur, better} {
			if a != nil && a.id == id {
				return a
			}
		}
		return nil
	}
	scheduleImprove := func() {
		improve.Reset(improveAfter[min(tries, len(improveAfter)-1)])
		tries++
	}
	// renew asks for a new connection; failed is the attempt that broke, if any.
	renew := func(failed string) {
		if p.offers {
			if begin(rand.Text()) {
				start("offer", cur)
			}
		} else {
			p.send(message{Type: "restart", ID: failed})
		}
		retry.Reset(answerTimeout)
	}

	for {
		select {
		case <-ctx.Done():
			return

		case now := <-p.online:
			if now && !online && p.conn.Load() == nil {
				if p.offers {
					renew("")
				} else {
					retry.Reset(offerGrace)
				}
			}
			online = now

		case <-retry.C:
			if online && (cur == nil || !cur.answered) {
				renew("")
			}

		case <-improve.C:
			if p.Path() != "relay" {
				continue
			}
			if online && beginBetter(rand.Text()) {
				start("offer", better)
			}
			scheduleImprove()

		case s := <-p.states:
			if s.a == better && better != nil {
				slog.Debug("direct connection state", "peer", p.ep.key[:8], "attempt", better.id, "state", s.state)
				if s.state == ice.ConnectionStateFailed {
					dropBetter()
					continue
				}
				old := cur
				cur, better = better, nil
				p.conn.Store(cur.conn)
				p.setPath(cur.agent)
				go p.bind.receive(p, cur.conn)
				go func() {
					select {
					case <-ctx.Done():
					case <-time.After(overlap):
					}
					old.agent.Close()
				}()
				continue
			}
			if s.a != cur || cur == nil {
				continue
			}
			slog.Debug("connection state", "peer", p.ep.key[:8], "attempt", cur.id, "state", s.state)
			switch s.state {
			case ice.ConnectionStateConnected:
				if p.conn.Load() == cur.conn {
					continue // recovered after a short interruption
				}
				p.conn.Store(cur.conn)
				p.setPath(cur.agent)
				p.heard.Store(false)
				go p.bind.receive(p, cur.conn)
				p.greet(cur.conn)
				if tries = 0; p.offers {
					scheduleImprove()
				}
			case ice.ConnectionStateFailed:
				id := cur.id
				drop()
				if online {
					renew(id)
				}
			}

		case m := <-p.inbox:
			slog.Debug("received", "peer", p.ep.key[:8], "type", m.Type, "attempt", m.ID, "candidate", m.Candidate)
			a := find(m.ID)
			switch {
			case m.Type == "offer" && m.Direct:
				if p.offers || p.conn.Load() == nil || a != nil || !beginBetter(m.ID) {
					continue
				}
				better.answered = true
				start("answer", better)
				better.conn, _ = better.agent.StartAccept(m.Ufrag, m.Pwd)
			case m.Type == "offer" && !p.offers && (cur == nil || cur.id != m.ID):
				if !begin(m.ID) {
					continue
				}
				cur.answered = true
				start("answer", cur)
				cur.conn, _ = cur.agent.StartAccept(m.Ufrag, m.Pwd)
			case m.Type == "answer" && p.offers && a != nil && !a.answered:
				a.answered = true
				a.conn, _ = a.agent.StartDial(m.Ufrag, m.Pwd)
			case m.Type == "candidate" && a != nil:
				if c, err := ice.UnmarshalCandidate(m.Candidate); err == nil && !p.avoid(c) {
					a.agent.AddRemoteCandidate(c)
				}
			case m.Type == "restart" && p.offers && (m.ID == "" || cur != nil && cur.id == m.ID):
				renew("")
			}
		}
	}
}

// greet passes the waiting handshake on. If both sides did it at once, each would
// answer the other and take neither answer, and WireGuard would stay silent until
// the next keepalive. So the answering side only does it if it hears nothing.
func (p *Peer) greet(c *ice.Conn) {
	send := func() {
		if b := p.handshake.Swap(nil); b != nil {
			c.Write(*b)
		}
	}
	if p.offers {
		send()
		return
	}
	time.AfterFunc(quiet, func() {
		if p.conn.Load() == c && !p.heard.Load() {
			send()
		}
	})
}

func (p *Peer) avoid(c ice.Candidate) bool {
	a, err := netip.ParseAddr(c.Address())
	return err != nil || p.cfg.Avoid(a.Unmap())
}

func (p *Peer) send(m message) {
	slog.Debug("sent", "peer", p.ep.key[:8], "type", m.Type, "attempt", m.ID, "candidate", m.Candidate)
	b, _ := json.Marshal(m)
	p.cfg.Send(p.ep.key, b)
}

func (p *Peer) setPath(agent *ice.Agent) {
	pair, err := agent.GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return
	}
	s := "relay"
	if pair.Local.Type() != ice.CandidateTypeRelay && pair.Remote.Type() != ice.CandidateTypeRelay {
		s = net.JoinHostPort(pair.Remote.Address(), strconv.Itoa(pair.Remote.Port()))
	}
	p.path.Store(&s)
}

func (p *Peer) newAttempt(ctx context.Context, id string, direct bool) (*attempt, error) {
	disconnected, failed, alive := disconnectedTimeout, failedTimeout, keepalive
	n, err := newNet(p.cfg.Web)
	if err != nil {
		return nil, err
	}
	types := []ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive}
	if !direct {
		types = append(types, ice.CandidateTypeRelay)
	}
	agent, err := ice.NewAgent(&ice.AgentConfig{
		Net:                 n,
		Urls:                p.cfg.Servers(),
		NetworkTypes:        []ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6},
		CandidateTypes:      types,
		MulticastDNSMode:    ice.MulticastDNSModeDisabled,
		DisconnectedTimeout: &disconnected,
		FailedTimeout:       &failed,
		KeepaliveInterval:   &alive,
		InterfaceFilter:     func(name string) bool { return name != p.cfg.Interface && !otherVPN(name) },
	})
	if err != nil {
		return nil, err
	}
	a := &attempt{id: id, agent: agent}
	err = agent.OnCandidate(func(c ice.Candidate) {
		if c != nil {
			p.send(message{Type: "candidate", ID: id, Candidate: c.Marshal()})
		}
	})
	if err == nil {
		err = agent.OnConnectionStateChange(func(s ice.ConnectionState) {
			if s != ice.ConnectionStateConnected && s != ice.ConnectionStateFailed {
				return
			}
			go func() { // never block the agent: run may be closing it
				select {
				case p.states <- stateChange{a, s}:
				case <-ctx.Done():
				}
			}()
		})
	}
	if err == nil {
		err = agent.OnSelectedCandidatePairChange(func(_, _ ice.Candidate) {
			go func() {
				if c := p.conn.Load(); c != nil && c == a.conn {
					p.setPath(agent)
				}
			}()
		})
	}
	if err != nil {
		agent.Close()
		return nil, err
	}
	return a, nil
}

// otherVPN recognizes interfaces of mesh VPNs. A tunnel inside their tunnel would
// win over a direct path, being "local", and break as soon as they are turned off.
func otherVPN(name string) bool {
	if runtime.GOOS == "android" && strings.HasPrefix(name, "tun") {
		return true // there is only one VPN at a time, ours
	}
	return strings.HasPrefix(name, "tailscale") || name == "wt0" || name == "CloudflareWARP" // wt0 is NetBird
}
