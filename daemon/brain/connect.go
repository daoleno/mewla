package brain

import (
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
)

// A reply can ask the person to connect a kind of data on their phone: an ask with connect=<kind>. Its button opens that
// kind there; Mewla itself answers the ask, once the phone says that the kind is connected to this computer.

// PhoneOffers is the phone data runtime's say in it (*phonedata.Manager, offer.go).
type PhoneOffers interface {
	// MayOffer: the kind's tool was called while it was off, and nothing speaks against the button.
	MayOffer(kind string) bool
	// Refuse is the person's no.
	Refuse(kind string)
}

// connectTries are the waits before each try to tell Brain that a kind is connected; a daemon that starts again tries anew.
var connectTries = []time.Duration{0, 30 * time.Second, 5 * time.Minute}

// SetPhoneOffers lets replies offer kinds of phone data. Without it their blocks are ordinary asks.
func (s *Store) SetPhoneOffers(offers PhoneOffers) {
	s.asksRead.Lock()
	defer s.asksRead.Unlock()
	s.phoneOffers = offers
}

// checkConnects takes the button from every block that names a kind nobody let be offered: the words of a reply, or of a
// message it repeats, make none.
func (s *Store) checkConnects(replies []asks.Reply) {
	// Asked already and not answered: said again it stays the same ask.
	open := map[string]bool{}
	for _, item := range openAsks(s.asks.All()) {
		open[item.Connect] = true
	}
	for _, reply := range replies {
		for i := range reply.Blocks {
			block := &reply.Blocks[i]
			if block.Connect != "" && (!block.Todo || s.phoneOffers == nil || !open[block.Connect] && !s.phoneOffers.MayOffer(block.Connect)) {
				block.Connect = ""
			}
		}
	}
}

// connectsSettled: Brain ended such an ask with what the person said in Chat, and the kind is not connected. That is a no.
func (s *Store) connectsSettled(replies []asks.Reply) {
	if s.phoneOffers == nil {
		return
	}
	for _, reply := range replies {
		for _, block := range reply.Blocks {
			if !block.Settled {
				continue
			}
			if item, err := s.asks.Get(block.ID); err == nil && item.Connect != "" && item.State == asks.Settled {
				s.phoneOffers.Refuse(item.Connect)
			}
		}
	}
}

// PhoneConnected hears which kinds are connected to this computer, names by kind. What Brain asked to have connected is
// answered with it: Brain hears so once and goes on with what needed it.
func (s *Service) PhoneConnected(names map[string]string) {
	if s == nil || s.store == nil || s.store.asks == nil {
		return
	}
	for _, item := range openAsks(s.store.asks.All()) {
		name, ok := names[item.Connect]
		if !ok || item.Connect == "" {
			continue
		}
		if _, busy := s.connecting.LoadOrStore(item.ID, true); !busy {
			go s.tellConnected(item, name)
		}
	}
}

func (s *Service) tellConnected(item asks.Ask, name string) {
	defer s.connecting.Delete(item.ID)
	for _, wait := range connectTries {
		time.Sleep(wait)
		now, err := s.store.asks.Get(item.ID)
		if err != nil || now.State != asks.Open || now.Connect != item.Connect {
			return
		}
		// One receipt for one ask and the time it was asked: told again it is the same message.
		if _, _, err = s.AnswerAsk(AskAnswer{ID: item.ID, Text: name + " is connected.", RequestID: "connected:" + now.AskedAt.UTC().Format(time.RFC3339Nano)}); err == nil {
			return
		}
		logger.Warn("Brain could not be told that phone data is connected", applog.Err(err))
	}
}
