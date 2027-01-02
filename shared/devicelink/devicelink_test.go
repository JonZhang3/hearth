package devicelink

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// line is one end of a connection that carries whole messages in memory.
type line struct {
	in   <-chan []byte
	out  chan<- []byte
	done chan struct{}
	end  func()
}

func newLine() (*line, *line) {
	a, b, done := make(chan []byte, 64), make(chan []byte, 64), make(chan struct{})
	end := sync.OnceFunc(func() { close(done) })
	return &line{a, b, done, end}, &line{b, a, done, end}
}

func (l *line) ReadMessage() ([]byte, error) {
	select {
	case message := <-l.in:
		return message, nil
	default:
	}
	select {
	case message := <-l.in:
		return message, nil
	case <-l.done:
		return nil, io.EOF
	}
}

func (l *line) WriteMessage(message []byte) error {
	select {
	case l.out <- bytes.Clone(message):
		return nil
	case <-l.done:
		return io.ErrClosedPipe
	}
}

func (l *line) Close() error { l.end(); return nil }

func newTestIdentity(t *testing.T) *Identity {
	t.Helper()
	identity, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := ParseIdentity(identity.Private())
	if err != nil || restored.Public() != identity.Public() {
		t.Fatalf("restored another identity: %v", err)
	}
	return restored
}

type accepted struct {
	connection *Conn
	key        PublicKey
	greeting   Greeting
	err        error
}

func TestConnectedDevicesKnowEachOther(t *testing.T) {
	laptop, studio := newTestIdentity(t), newTestIdentity(t)
	near, far := newLine()
	result := make(chan accepted, 1)
	go func() {
		connection, key, greeting, err := Accept(far, studio, Greeting{Name: "Studio"}, func(key PublicKey) bool { return key == laptop.Public() })
		result <- accepted{connection, key, greeting, err}
	}()
	connection, greeting, err := Connect(near, laptop, studio.Public(), "Laptop\u202e\n")
	if err != nil {
		t.Fatal(err)
	}
	other := <-result
	if other.err != nil || other.key != laptop.Public() || other.greeting.Name != "Laptop" || greeting.Name != "Studio" {
		t.Fatalf("greetings: %+v, %+v", other, greeting)
	}
	// More than fits in one message, both ways.
	sent := bytes.Repeat([]byte("hearth"), 50_000)
	for _, ends := range [][2]*Conn{{connection, other.connection}, {other.connection, connection}} {
		go func() { _, _ = ends[0].Write(sent) }()
		got := make([]byte, len(sent))
		if _, err := io.ReadFull(ends[1], got); err != nil || !bytes.Equal(got, sent) {
			t.Fatalf("the data changed on the way: %v", err)
		}
	}
}

func TestStrangersAndImpostorsAreRefused(t *testing.T) {
	stranger, studio, impostor := newTestIdentity(t), newTestIdentity(t), newTestIdentity(t)
	near, far := newLine()
	result := make(chan error, 1)
	go func() {
		_, _, _, err := Accept(far, studio, Greeting{Name: "Studio"}, func(PublicKey) bool { return false })
		result <- err
	}()
	_, greeting, err := Connect(near, stranger, studio.Public(), "Stranger")
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.Reason != RefusedUnknown || greeting.Name != "" {
		t.Fatalf("a stranger got %v, %+v", err, greeting)
	}
	if !errors.As(<-result, &refused) {
		t.Fatal("the computer did not refuse the stranger")
	}

	// Another computer that answers at the address of the paired one.
	near, far = newLine()
	go func() {
		_, _, _, err := Accept(far, impostor, Greeting{Name: "Studio"}, func(PublicKey) bool { return true })
		result <- err
	}()
	if _, _, err := Connect(near, stranger, studio.Public(), "Laptop"); err == nil {
		t.Fatal("connected to an impostor")
	}
	if <-result == nil {
		t.Fatal("the impostor could read the greeting")
	}
}

func TestChangedDataEndsTheConnection(t *testing.T) {
	laptop, studio := newTestIdentity(t), newTestIdentity(t)
	near, far := newLine()
	result := make(chan accepted, 1)
	go func() {
		connection, _, _, err := Accept(far, studio, Greeting{Name: "Studio"}, func(PublicKey) bool { return true })
		result <- accepted{connection: connection, err: err}
	}()
	if _, _, err := Connect(near, laptop, studio.Public(), "Laptop"); err != nil {
		t.Fatal(err)
	}
	other := <-result
	if err := near.WriteMessage(make([]byte, 40)); err != nil {
		t.Fatal(err)
	}
	if _, err := other.connection.Read(make([]byte, 10)); err == nil {
		t.Fatal("read data that the device did not send")
	}
	if _, err := near.ReadMessage(); err == nil {
		t.Fatal("the connection goes on after a forged message")
	}
}

type paired struct {
	pairing *Pairing
	err     error
}

func startPairing(messages Messages, identity *Identity, code string, own Greeting, controlled bool) <-chan paired {
	result := make(chan paired, 1)
	go func() {
		pairing, err := Pair(messages, identity, code, own, controlled)
		result <- paired{pairing, err}
	}()
	return result
}

func TestPairing(t *testing.T) {
	laptop, studio := newTestIdentity(t), newTestIdentity(t)
	near, far := newLine()
	code := NewCode()
	typed, err := ParseCode(strings.ToLower(code[:4]) + "-" + code[4:] + "\n")
	if err != nil || typed != code {
		t.Fatalf("%q was read as %q: %v", code, typed, err)
	}
	a, b := startPairing(near, laptop, code, Greeting{Name: "Laptop", Kind: KindPhone}, false), startPairing(far, studio, code, Greeting{Name: "Studio"}, true)
	laptopSide, studioSide := <-a, <-b
	if laptopSide.err != nil || studioSide.err != nil {
		t.Fatal(laptopSide.err, studioSide.err)
	}
	one, two := laptopSide.pairing, studioSide.pairing
	if one.Number != two.Number || len(one.Number) != 6 || one.Name != "Studio" || two.Name != "Laptop" ||
		one.Kind != "" || two.Kind != KindPhone || one.Key != studio.Public() || two.Key != laptop.Public() {
		t.Fatalf("the devices disagree: %+v, %+v", one, two)
	}
	want := Computer{Relay: "https://relay.example.com", Address: "abc"}
	if err := two.Answer(true, want); err != nil {
		t.Fatal(err)
	}
	if got, allowed, err := one.Wait(); err != nil || !allowed || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v, %v", got, allowed, err)
	}
}

func TestPairingNeedsTheSameCode(t *testing.T) {
	near, far := newLine()
	a := startPairing(near, newTestIdentity(t), "AAAAAAAA", Greeting{Name: "Laptop"}, false)
	b := startPairing(far, newTestIdentity(t), "BBBBBBBB", Greeting{Name: "Studio"}, true)
	if first, second := <-a, <-b; first.err == nil || second.err == nil {
		t.Fatal("paired with another code")
	}
}

// A relay that knows the code and pairs with both devices itself shows them
// different numbers.
func TestSomebodyInBetweenChangesTheNumber(t *testing.T) {
	for range 3 { // Once in a million the numbers are the same by chance.
		near, relayNear := newLine()
		relayFar, far := newLine()
		between := newTestIdentity(t)
		a := startPairing(near, newTestIdentity(t), "AAAAAAAA", Greeting{Name: "Laptop"}, false)
		b := startPairing(far, newTestIdentity(t), "AAAAAAAA", Greeting{Name: "Studio"}, true)
		startPairing(relayNear, between, "AAAAAAAA", Greeting{Name: "Studio"}, true)
		startPairing(relayFar, between, "AAAAAAAA", Greeting{Name: "Laptop"}, false)
		first, second := <-a, <-b
		if first.err != nil || second.err != nil {
			t.Fatal(first.err, second.err)
		}
		if first.pairing.Number != second.pairing.Number {
			return
		}
	}
	t.Fatal("the numbers do not show that somebody is in between")
}

func TestParseCodeRefusesOtherText(t *testing.T) {
	for _, text := range []string{"", "K7QM", "K7QM-4TX0", "K7QM-4TXPP", "K7QM_4TX"} {
		if code, err := ParseCode(text); err == nil {
			t.Errorf("%q was read as %q", text, code)
		}
	}
}

// A phone finds the computer with nothing but the scanned text.
func TestInvitation(t *testing.T) {
	studio := newTestIdentity(t)
	want := Invitation{Secret: NewSecret(), Fingerprint: studio.Public().Fingerprint(), Addresses: []string{"192.168.1.8:7483", "10.0.0.2:50123"}, Relay: "https://relay.example.com"}
	for _, relay := range []string{"", want.Relay, want.Relay + "/"} { // Of even and odd length.
		want.Relay = relay
		text, err := want.Text()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := ParseInvitation(text); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v became %+v: %v", want, got, err)
		}
		if strings.Trim(text, base45Letters) != "" {
			t.Fatalf("%q takes more space than needed", text)
		}
	}
	// What does not fit is left out, and the rest stays readable.
	more := want
	more.Addresses = []string{"[fd00::1]:7483", "10.0.0.1:1", "10.0.0.2:2", "10.0.0.3:3", "10.0.0.4:4"}
	text, err := more.Text()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseInvitation(text); err != nil || !reflect.DeepEqual(got.Addresses, more.Addresses[1:4]) || got.Relay != more.Relay {
		t.Fatalf("got %+v: %v", got, err)
	}
	// Any cut or foreign code is refused and never panics.
	for end := range len(text) - len("https://relay.example.com/")*3/2 - 3 {
		if got, err := ParseInvitation(text[:end]); err == nil {
			t.Fatalf("%d letters were read as %+v", end, got)
		}
	}
	for _, foreign := range []string{"https://example.com", "HEARTH:", "HEARTH:abc", "HEARTH:::::", "K7QM4TXP"} {
		if _, err := ParseInvitation(foreign); !errors.Is(err, ErrNotInvitation) {
			t.Errorf("%q gave %v", foreign, err)
		}
	}
	if _, err := ParseInvitation(invitationPrefix + base45([]byte{invitationVersion + 1, 1, 2})); !errors.Is(err, ErrNewerInvitation) {
		t.Errorf("a newer code gave %v", err)
	}
}
