package coordinator

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "sitka/gen/sitka/v1"
	"sitka/gen/sitka/v1/sitkav1connect"
	"sitka/internal/client"
)

// fakeAPI has one network "net". A node's token and session equal its id.
type fakeAPI struct {
	mu      sync.Mutex
	nodes   []string
	down    bool
	closed  bool
	alone   bool // people do not see each other; "c" is a server
	changes chan *pb.WatchChangesResponse
}

func (f *fakeAPI) set(nodes ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nodes = nodes
}

func (f *fakeAPI) Authenticate(_ context.Context, r *connect.Request[pb.AuthenticateRequest]) (*connect.Response[pb.AuthenticateResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case f.down:
		return nil, connect.NewError(connect.CodeInternal, nil)
	case r.Msg.Token != r.Msg.NodeId:
		return nil, connect.NewError(connect.CodeUnauthenticated, nil)
	case !slices.Contains(f.nodes, r.Msg.NodeId):
		return nil, connect.NewError(connect.CodePermissionDenied, nil)
	}
	return connect.NewResponse(&pb.AuthenticateResponse{SessionId: r.Msg.Token, NetworkId: "net", ExpiresAt: timestamppb.New(time.Now().Add(time.Hour))}), nil
}

func (f *fakeAPI) GetNetworkSnapshot(context.Context, *connect.Request[pb.GetNetworkSnapshotRequest]) (*connect.Response[pb.GetNetworkSnapshotResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &pb.NetworkSnapshot{NetworkId: "net", Isolated: f.alone, Closed: f.closed}
	for _, n := range f.nodes {
		node := &pb.Node{Id: n, UserEmail: n + "@example.com"}
		if n == "c" {
			node.UserEmail = ""
		}
		s.Nodes = append(s.Nodes, node)
		s.Records = append(s.Records, &pb.DnsRecord{Name: n, NodeId: n})
	}
	return connect.NewResponse(&pb.GetNetworkSnapshotResponse{Snapshot: s}), nil
}

func (f *fakeAPI) WatchChanges(ctx context.Context, _ *connect.Request[pb.WatchChangesRequest], s *connect.ServerStream[pb.WatchChangesResponse]) error {
	s.Send(&pb.WatchChangesResponse{All: true})
	for {
		select {
		case <-ctx.Done():
			return nil
		case m := <-f.changes:
			if err := s.Send(m); err != nil {
				return err
			}
		}
	}
}

func serve(t *testing.T, path string, h http.Handler) string {
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.Protocols = Protocols()
	srv.Start()
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return srv.URL
}

type node struct {
	t      *testing.T
	stream *connect.BidiStreamForClient[pb.ConnectRequest, pb.ConnectResponse]
}

func (n node) send(m *pb.ConnectRequest) {
	if err := n.stream.Send(m); err != nil {
		n.t.Error(err)
	}
}

// until reads messages until match accepts one, and returns the final error.
func (n node) until(match func(*pb.ConnectResponse) bool) error {
	n.t.Helper()
	done := make(chan error, 1)
	go func() {
		for {
			m, err := n.stream.Receive()
			if err != nil || match(m) {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		n.t.Fatal("no such message")
		return nil
	}
}

func online(want ...string) func(*pb.ConnectResponse) bool {
	return func(m *pb.ConnectResponse) bool {
		var got []string
		for _, n := range m.GetSnapshot().GetNodes() {
			if n.Online {
				got = append(got, n.Id)
			}
		}
		return slices.Equal(got, want)
	}
}

func never(*pb.ConnectResponse) bool { return false }

func TestHub(t *testing.T) {
	api := &fakeAPI{nodes: []string{"a", "b", "c"}, changes: make(chan *pb.WatchChangesResponse)}
	path, h := sitkav1connect.NewAccessServiceHandler(api)
	hub := NewHub(AccessClient(serve(t, path, h), "secret"), func(string) (*pb.Relay, error) { return &pb.Relay{Port: 1}, nil })
	go hub.Watch(t.Context())
	path, h = sitkav1connect.NewCoordinatorServiceHandler(hub)
	server := client.Account{Server: serve(t, path, h)}
	join := func(id, token string) node {
		n := node{t, server.Coordinate(t.Context())}
		n.send(&pb.ConnectRequest{Message: &pb.ConnectRequest_Hello{Hello: &pb.Hello{Token: token, NodeId: id}}})
		return n
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	denied := func(err error, want bool) {
		t.Helper()
		if err == nil || client.Denied(err) != want {
			t.Fatalf("got %v, want denial: %v", err, want)
		}
	}

	denied(join("a", "wrong").until(never), true)
	denied(join("x", "x").until(never), true)

	a, b := join("a", "a"), join("b", "b")
	must(a.until(online("a", "b")))
	must(b.until(online("a", "b")))

	// The sender is set by the server, and unknown receivers are ignored.
	signal := func(to string) *pb.ConnectRequest {
		return &pb.ConnectRequest{Message: &pb.ConnectRequest_Signal{Signal: &pb.Signal{NodeId: to, Payload: []byte("hi")}}}
	}
	a.send(signal("nobody"))
	a.send(signal("b"))
	must(b.until(func(m *pb.ConnectResponse) bool { return m.GetSignal().GetNodeId() == "a" }))

	// A second connection of the same node replaces the first one.
	a2 := join("a", "a")
	denied(a.until(never), false)
	must(a2.until(online("a", "b")))

	// Losing access closes the node and updates the others.
	api.set("a", "c")
	api.changes <- &pb.WatchChangesResponse{NetworkIds: []string{"net"}}
	denied(b.until(never), true)
	must(a2.until(online("a")))

	c := join("c", "c")
	must(a2.until(online("a", "c")))
	api.changes <- &pb.WatchChangesResponse{ClosedSessionIds: []string{"c"}}
	denied(c.until(never), true)
	must(a2.until(online("a")))

	// In an isolated network people see servers only, and servers see everyone.
	api.mu.Lock()
	api.nodes, api.alone = []string{"a", "b", "c"}, true
	api.mu.Unlock()
	b, c = join("b", "b"), join("c", "c")
	must(a2.until(online("a", "c")))
	must(b.until(func(m *pb.ConnectResponse) bool {
		return online("b", "c")(m) && len(m.GetSnapshot().Records) == 2
	}))
	must(c.until(online("a", "b", "c")))

	// An outage of the api must not look like a refusal.
	api.mu.Lock()
	api.down = true
	api.mu.Unlock()
	denied(join("c", "c").until(never), false)
}

func TestWrongSecretIsNotADenial(t *testing.T) {
	url := serve(t, "/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Sitka-Secret", "rejected")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	_, err := AccessClient(url, "x").Authenticate(t.Context(), connect.NewRequest(&pb.AuthenticateRequest{}))
	if err == nil || denied(err) || client.Denied(public(err)) {
		t.Fatalf("got %v", err)
	}
}

func TestRelayOnlyConnectsClients(t *testing.T) {
	r, err := NewRelay("127.0.0.1:0", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, proto := range []stun.ProtoType{stun.ProtoTypeUDP, stun.ProtoTypeTCP} {
		var agents [2]*ice.Agent
		for i := range agents {
			cred, err := r.Credentials("node")
			if err != nil {
				t.Fatal(err)
			}
			agents[i], err = ice.NewAgent(&ice.AgentConfig{
				Urls:           []*stun.URI{{Scheme: stun.SchemeTypeTURN, Host: "127.0.0.1", Port: int(cred.Port), Username: cred.Username, Password: cred.Password, Proto: proto}},
				NetworkTypes:   []ice.NetworkType{ice.NetworkTypeUDP4},
				CandidateTypes: []ice.CandidateType{ice.CandidateTypeRelay},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer agents[i].Close()
		}
		for i, a := range agents {
			a.OnCandidate(func(c ice.Candidate) {
				if c != nil {
					if c.Address() != "127.0.0.1" {
						t.Errorf("relayed address %s is reachable from outside", c.Address())
					}
					agents[1-i].AddRemoteCandidate(c)
				}
			})
		}
		for _, a := range agents {
			if err := a.GatherCandidates(); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		u0, p0, _ := agents[0].GetLocalUserCredentials()
		u1, p1, _ := agents[1].GetLocalUserCredentials()
		accepted := make(chan *ice.Conn, 1)
		go func() {
			c, err := agents[1].Accept(ctx, u0, p0)
			if err != nil {
				t.Error(err)
			}
			accepted <- c
		}()
		c, err := agents[0].Dial(ctx, u1, p1)
		if err != nil {
			t.Fatalf("%v: %v", proto, err)
		}
		c.Write([]byte("hi"))
		buf := make([]byte, 10)
		if n, err := (<-accepted).Read(buf); err != nil || string(buf[:n]) != "hi" {
			t.Fatalf("got %q, %v", buf[:n], err)
		}
	}
}

func TestRelated(t *testing.T) {
	node := func(id, gateway string, routes ...string) *pb.Node {
		return &pb.Node{Id: id, GatewayNodeId: gateway, Routes: routes, Exit: id == "git", Domains: []string{id + ".example.com"}}
	}
	full := &pb.NetworkSnapshot{
		Closed: true,
		Nodes: []*pb.Node{
			node("ann", ""), node("ben", ""), node("git", "", "192.168.1.0/24", "192.168.2.0/24"), node("gate", ""), node("router", "gate", "192.168.3.0/24"), node("lone", ""),
		},
		Records: []*pb.DnsRecord{{Name: "git", NodeId: "git"}, {Name: "ben", NodeId: "ben"}, {Name: "printer"}},
		Rules: []*pb.Rule{
			{FromNodeIds: []string{"ann"}, ToNodeId: "git", Protocol: "tcp"},
			{FromNodeIds: []string{"ann"}, ToNodeId: "git", ToRoute: "192.168.1.0/24"},
			{FromNodeIds: []string{"ann"}, ToNodeId: "router"},
			{FromNodeIds: []string{"router"}, ToNodeId: "ben"},
			{FromNodeIds: []string{"ben"}, ToNodeId: "git", ToInternet: true},
		},
	}
	for self, want := range map[string]string{
		"ann":  "ann git[192.168.1.0/24] gate router rules:0 names:git,printer",
		"ben":  "ben git+internet gate router[192.168.3.0/24] rules:1 names:git,ben,printer",
		"git":  "ann ben git[192.168.1.0/24 192.168.2.0/24]+internet rules:3 names:git,ben,printer",
		"gate": "ann ben gate router[192.168.3.0/24] rules:1 names:ben,printer",
		"lone": "lone rules:0 names:printer",
	} {
		s := proto.CloneOf(full)
		related(s, self)
		got, names := "", []string{}
		for _, n := range s.Nodes {
			got += n.Id
			if len(n.Routes) > 0 {
				got += fmt.Sprint(n.Routes)
			}
			if n.Exit {
				got += "+internet"
			}
			if n.Id != self && n.GatewayNodeId != self && n.Exit != (len(n.Domains) > 0) {
				t.Errorf("%s sees sites of %s", self, n.Id)
			}
			got += " "
		}
		for _, r := range s.Records {
			names = append(names, r.Name)
		}
		if got += fmt.Sprintf("rules:%d names:%s", len(s.Rules), strings.Join(names, ",")); got != want {
			t.Errorf("%s sees\n%s, want\n%s", self, got, want)
		}
	}
	full.Rules = []*pb.Rule{{FromEveryone: true, ToEverything: true}}
	if related(full, "lone"); len(full.Nodes) != 6 || len(full.Rules) != 1 || full.Rules[0].FromNodeIds != nil || len(full.Nodes[2].Routes) != 2 {
		t.Errorf("a rule for everything: %v", full)
	}
}

func TestOldClientsStayOut(t *testing.T) {
	c := &peerConn{node: "a", kicked: make(chan error, 1), changed: make(chan struct{}, 1)}
	api := &fakeAPI{nodes: []string{"a"}, closed: true, changes: make(chan *pb.WatchChangesResponse)}
	path, h := sitkav1connect.NewAccessServiceHandler(api)
	hub := NewHub(AccessClient(serve(t, path, h), "secret"), nil)
	hub.join("net", c)
	if err := hub.update(t.Context(), c.net); err != nil || len(c.kicked) != 1 || <-c.kicked != errOld {
		t.Fatalf("an old client stays, %v", err)
	}
	c.rules = true
	if err := hub.update(t.Context(), c.net); err != nil || len(c.kicked) != 0 {
		t.Fatalf("a new client was sent away, %v", err)
	}
}
