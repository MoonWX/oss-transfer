package queueconfig

// These messages are only exchanged with the queue companion over private
// OS pipes. No listener, credential file or administrator token is involved.
const Protocol = 1

type Launch struct {
	Version    int
	Connection Connection
	Route      Route
	Probe      bool
}
type Result struct {
	Version       int
	OK            bool
	TransportOnly bool
}
type Message struct {
	Sequence   uint64
	CallbackID string
	Body       []byte
	Problem    string
}
type Receipt struct {
	Sequence uint64
	Success  bool
}
type Envelope struct {
	RouteID    string   `json:"ossTransferRoute"`
	CallbackID string   `json:"callbackId"`
	Bucket     string   `json:"bucket"`
	Keys       []string `json:"keys"`
}
