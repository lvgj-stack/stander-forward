package common

type ConnectorType string

const TCPConnector ConnectorType = "TCP"
const TLSConnector ConnectorType = "TLS"

type NodeRole string

const (
	Controller NodeRole = "Controller"
	Agent      NodeRole = "Agent"
)

const KeyHeader = "X-Key"

func (n NodeRole) String() string {
	return string(n)
}
