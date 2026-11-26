//go:build !linux

package nl80211

// Client is present on non-Linux hosts so platform-neutral consumers compile.
// Every operation returns ErrUnsupported.
type Client struct{}

func Open() (*Client, error)                       { return nil, ErrUnsupported }
func (c *Client) Close() error                     { return nil }
func (c *Client) Stations(int) ([]Station, error)  { return nil, ErrUnsupported }
func (c *Client) Interfaces() ([]Interface, error) { return nil, ErrUnsupported }
func (c *Client) GetStation(int, [6]byte) (Station, bool, error) {
	return Station{}, false, ErrUnsupported
}
func (c *Client) SetStationAirtimeWeight(int, [6]byte, uint16) error { return ErrUnsupported }
func (c *Client) SetPowerSave(int, bool) error                       { return ErrUnsupported }
func (c *Client) SurveyInUse(int) (Survey, bool, error) {
	return Survey{}, false, ErrUnsupported
}
func (c *Client) NewStationInterface(int, string, bool) error { return ErrUnsupported }
func (c *Client) NewMeshInterface(int, string) error          { return ErrUnsupported }
func (c *Client) DeleteInterface(int) error                   { return ErrUnsupported }

func Stations(int) ([]Station, error)  { return nil, ErrUnsupported }
func Interfaces() ([]Interface, error) { return nil, ErrUnsupported }
func GetStation(int, [6]byte) (Station, bool, error) {
	return Station{}, false, ErrUnsupported
}
func SetStationAirtimeWeight(int, [6]byte, uint16) error { return ErrUnsupported }
func SurveyInUse(int) (Survey, bool, error)              { return Survey{}, false, ErrUnsupported }
func SetPowerSave(int, bool) error                       { return ErrUnsupported }
func NewStationInterface(int, string, bool) error        { return ErrUnsupported }
func NewMeshInterface(int, string) error                 { return ErrUnsupported }
func DeleteInterface(int) error                          { return ErrUnsupported }
func SetInterfaceUp(string) error                        { return ErrUnsupported }

func (c *Client) VendorCmd(int, uint32, uint32, []byte) ([]byte, error) {
	return nil, ErrUnsupported
}
func VendorCmd(int, uint32, uint32, []byte) ([]byte, error) { return nil, ErrUnsupported }

func (c *Client) SendFrame(int, uint32, []byte) (uint64, error) { return 0, ErrUnsupported }
func (c *Client) RegisterFrame(int, uint16, []byte) error       { return ErrUnsupported }
func SendFrame(int, uint32, []byte) (uint64, error)             { return 0, ErrUnsupported }

type EventListener struct{}

func OpenEventListener(...string) (*EventListener, error) { return nil, ErrUnsupported }
func (l *EventListener) Recv([]byte) (Event, error)       { return Event{}, ErrUnsupported }
func (l *EventListener) Fd() int                          { return -1 }
func (l *EventListener) Close() error                     { return nil }
