package p2p

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net"
	"net/netip"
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
)

// Config describes how this node reaches others.
type Config struct {
	Self string // own public key, hex
	// Servers returns the current STUN and TURN servers.
	Servers func() []*stun.URI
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
	var cur *attempt
	online := false
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	drop := func() {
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
		a, err := p.newAttempt(ctx, id)
		if err != nil {
			slog.Error("cannot prepare a connection", "err", err)
			retry.Reset(answerTimeout)
			return false
		}
		cur = a
		return true
	}
	start := func(kind string) {
		ufrag, pwd, err := cur.agent.GetLocalUserCredentials()
		if err != nil {
			return
		}
		p.send(message{Type: kind, ID: cur.id, Ufrag: ufrag, Pwd: pwd})
		if err := cur.agent.GatherCandidates(); err != nil {
			slog.Error("cannot gather addresses", "err", err)
		}
	}
	// renew asks for a new connection; failed is the attempt that broke, if any.
	renew := func(failed string) {
		if p.offers {
			if begin(rand.Text()) {
				start("offer")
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

		case s := <-p.states:
			if s.a != cur {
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
			case ice.ConnectionStateFailed:
				id := cur.id
				drop()
				if online {
					renew(id)
				}
			}

		case m := <-p.inbox:
			slog.Debug("received", "peer", p.ep.key[:8], "type", m.Type, "attempt", m.ID, "candidate", m.Candidate)
			switch {
			case m.Type == "offer" && !p.offers && (cur == nil || cur.id != m.ID):
				if !begin(m.ID) {
					continue
				}
				cur.answered = true
				start("answer")
				cur.conn, _ = cur.agent.StartAccept(m.Ufrag, m.Pwd)
			case m.Type == "answer" && p.offers && cur != nil && cur.id == m.ID && !cur.answered:
				cur.answered = true
				cur.conn, _ = cur.agent.StartDial(m.Ufrag, m.Pwd)
			case m.Type == "candidate" && cur != nil && cur.id == m.ID:
				if c, err := ice.UnmarshalCandidate(m.Candidate); err == nil && !p.avoid(c) {
					cur.agent.AddRemoteCandidate(c)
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

func (p *Peer) newAttempt(ctx context.Context, id string) (*attempt, error) {
	disconnected, failed, alive := disconnectedTimeout, failedTimeout, keepalive
	n, err := newNet()
	if err != nil {
		return nil, err
	}
	agent, err := ice.NewAgent(&ice.AgentConfig{
		Net:                 n,
		Urls:                p.cfg.Servers(),
		NetworkTypes:        []ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6},
		CandidateTypes:      []ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive, ice.CandidateTypeRelay},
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
	return strings.HasPrefix(name, "tailscale") || name == "wt0" || name == "CloudflareWARP" // wt0 is NetBird
}
