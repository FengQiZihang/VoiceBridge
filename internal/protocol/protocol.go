package protocol

type Event struct {
	Kind       string `json:"kind"`
	ID         string `json:"id,omitempty"`
	Text       string `json:"text,omitempty"`
	PhoneToken string `json:"phone_token,omitempty"`
	Label      string `json:"label,omitempty"`
	Deadline   int64  `json:"deadline,omitempty"`
}

type Result struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

type Session struct {
	ID           string `json:"id"`
	DesktopToken string `json:"desktop_token"`
	Invite       string `json:"invite"`
	ExpiresAt    string `json:"expires_at"`
}
