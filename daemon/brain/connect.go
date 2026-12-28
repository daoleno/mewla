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
	// Refuse is the person's no, pressed by them. It lasts.
	Refuse(kind string)
	// Hold: Brain closed the offer in Chat, whatever the reason. It is not offered again for a while.
	Hold(kind string)
	// PersonSpoke is a message of the person's own to Brain.
	PersonSpoke()
}

// connectedReceipt opens the receipt of Mewla's own word that a kind is connected: no message of the person's.
const connectedReceipt = "phone-connected:"

// emojiReceipt opens the receipt of an emoji put on a message: the person's, and no words.
const emojiReceipt = "emoji:"

// connectTries are the waits before each try to tell Brain that a kind is connected. When they are over, or the daemon
// starts again, the next one to try is Brain's Host coming up (main.go TellPhoneConnected).
var connectTries = []time.Duration{0, 30 * time.Second, 5 * time.Minute}

// SetPhoneOffers lets replies offer kinds of phone data. Without it their blocks are ordinary asks.
func (s *Store) SetPhoneOffers(offers PhoneOffers) {
	s.phoneOffers.Store(&offers)
}

func (s *Store) offers() PhoneOffers {
	if offers := s.phoneOffers.Load(); offers != nil {
		return *offers
	}
	return nil
}

// checkConnects takes the button from every block that names a kind nobody let be offered: the words of a reply, or of a
// message it repeats, make none.
func (s *Store) checkConnects(replies []asks.Reply) {
	offers := s.offers()
	// Asked already and not answered: said again it stays the same ask.
	open := map[string]bool{}
	for _, item := range openAsks(s.asks.All()) {
		open[item.Connect] = true
	}
	for _, reply := range replies {
		for i := range reply.Blocks {
			block := &reply.Blocks[i]
			if block.Connect != "" && (!block.Todo || offers == nil || !open[block.Connect] && !offers.MayOffer(block.Connect)) {
				block.Connect = ""
			}
		}
	}
}

// connectsSettled: Brain ended such an ask itself, with what the person said in Chat or because it no longer matters.
func (s *Store) connectsSettled(replies []asks.Reply) {
	offers := s.offers()
	if offers == nil {
		return
	}
	for _, reply := range replies {
		for _, block := range reply.Blocks {
			if !block.Settled {
				continue
			}
			if item, err := s.asks.Get(block.ID); err == nil && item.Connect != "" && item.State == asks.Settled {
				offers.Hold(item.Connect)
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
		if _, _, err = s.answerAsk(now, name+" is connected.", connectedReceipt+item.ID+":"+now.AskedAt.UTC().Format(time.RFC3339Nano)); err == nil {
			return
		}
		logger.Warn("Brain could not be told that phone data is connected", applog.Err(err))
	}
}
