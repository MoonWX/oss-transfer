package queueconfig

// These messages are only exchanged with the queue companion over private
// OS pipes. No listener, credential file or administrator token is involved.
const Protocol = 1

type Launch struct {
	// Opt in so a newer companion never sends control messages to an
	// older Master which only understands object notifications.
	ReportGaps           bool
	ReportAvailability   bool
	ReportConsumerHealth bool
	Version              int
	Connection           Connection
	Route                Route
	Probe                bool
}
type Result struct {
	Version        int
	OK             bool
	TransportOnly  bool
	ConsumerHealth bool
}

// QueueGap is the broker's evidence that a previously unread position
// is no longer available. Kafka reports the partition's low watermark.
// Redis uses partition -1 and the two components of a deleted ID
// or the last position below the retained head of a trimmed range.
type QueueGap struct {
	Partition int32
	Offset    uint64
	Sequence  uint64
}

// Availability is a private driver observation, never decoded from user data.
type Availability struct{ Online bool }

type Message struct {
	Broker *Availability
	// Consumer is advisory only. A successful pull is not a broker
	// transition, a delivery receipt or evidence of a missed event.
	Consumer   *Availability
	Gap        *QueueGap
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
