package runtime

import (
	"errors"
	"sync"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

// SidebarStorage is the original SidebarStorage persistence surface.
type SidebarStorage interface {
	ReadSidebar() (*c.SidebarState, error)
	PinSidebar(c.SidebarPinInput) error
	MoveSidebar(c.SidebarMoveInput) error
}

// SidebarService ports the original host's three Sidebar cases. Serialization
// keeps each synchronous write/read pair together under Go's concurrent RPC
// dispatcher. Event delivery occurs outside the service lock so a listener can
// request a fresh snapshot without deadlocking the mutation that invalidated it.
type SidebarService struct {
	mu      sync.Mutex
	storage SidebarStorage
	events  *RuntimeEventBus
}

func NewSidebarService(storage SidebarStorage, events *RuntimeEventBus) *SidebarService {
	if storage == nil || events == nil {
		panic("Sidebar service requires storage and events")
	}
	return &SidebarService{storage: storage, events: events}
}

func (s *SidebarService) Handle(request c.Request) (*c.SidebarState, error) {
	state, changed, err := s.execute(request)
	if err != nil {
		return nil, err
	}
	if changed {
		if _, err = s.events.Publish(c.RuntimeEvent{Type: "sidebar.changed"}); err != nil {
			return nil, err
		}
	}
	return state, nil
}
func (s *SidebarService) execute(request c.Request) (*c.SidebarState, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch request.Method {
	case "sidebar.get":
		if err := c.ParseSidebarGetInput(request.Params); err != nil {
			return nil, false, err
		}
	case "sidebar.pin":
		input, err := c.ParseSidebarPinInput(request.Params)
		if err != nil {
			return nil, false, err
		}
		if err = s.storage.PinSidebar(input); err != nil {
			return nil, false, err
		}
	case "sidebar.move":
		input, err := c.ParseSidebarMoveInput(request.Params)
		if err != nil {
			return nil, false, err
		}
		if err = s.storage.MoveSidebar(input); err != nil {
			return nil, false, err
		}
	default:
		return nil, false, errors.New("unsupported Sidebar method")
	}
	state, err := s.storage.ReadSidebar()
	return state, request.Method != "sidebar.get", err
}
