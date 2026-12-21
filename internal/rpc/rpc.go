// Package rpc describes the only requests accepted from a paired phone.
// Paths, environment, provider, sandbox and shell arguments are never set by it.
package rpc

type Request struct {
	Op         string `json:"op"`                // list, read, projects, create, send, stop, decide
	Project    string `json:"project,omitempty"` // computer-issued ID, empty for a direct chat
	Thread     string `json:"thread,omitempty"`
	Cursor     string `json:"cursor,omitempty"`
	Archived   bool   `json:"archived,omitempty"`
	Search     string `json:"search,omitempty"`
	Text       string `json:"text,omitempty"`
	Turn       string `json:"turn,omitempty"`
	Approval   string `json:"approval,omitempty"`
	Allow      bool   `json:"allow,omitempty"`
	Upload     string `json:"upload,omitempty"`
	Name       string `json:"name,omitempty"`
	Size       int    `json:"size,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Data       string `json:"data,omitempty"`
	Attachment string `json:"attachment,omitempty"`
}

type Project struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type Thread struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Project  string `json:"project"`
	Updated  int64  `json:"updated"` // Unix seconds
	Running  bool   `json:"running"`
	Archived bool   `json:"archived"`
}

type Message struct {
	ID   string `json:"id"`
	Role string `json:"role"` // user, assistant, progress, action, error
	Text string `json:"text"`
}

type Approval struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // command, file
	Detail string `json:"detail"`
}

type Response struct {
	Received  int        `json:"received,omitempty"`
	Projects  []Project  `json:"projects,omitempty"`
	Error     string     `json:"error,omitempty"` // safe user-facing Chinese text
	Threads   []Thread   `json:"threads,omitempty"`
	Next      string     `json:"next,omitempty"` // opaque cursor for older pages of list/read
	Thread    *Thread    `json:"thread,omitempty"`
	Messages  []Message  `json:"messages,omitempty"` // oldest first
	Turn      string     `json:"turn,omitempty"`     // only a turn started by this connector can be stopped
	Approvals []Approval `json:"approvals,omitempty"`
	CanSend   bool       `json:"canSend"`
}
