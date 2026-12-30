package statusbar

// DetailRowView is a single sanitized key-value row in an item's detail popover.
type DetailRowView struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

// DetailView is the sanitized structured detail popover for a status bar item.
type DetailView struct {
	Title string          `json:"title"`
	Rows  []DetailRowView `json:"rows,omitempty"`
}

// ActionView is a sanitized whitelisted click action on a status bar item.
type ActionView struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
	Label string `json:"label,omitempty"`
}

// ItemView is a single sanitized rendered entry in a conversation status bar.
type ItemView struct {
	ID         string      `json:"id"`
	ProviderID string      `json:"providerId"`
	Text       string      `json:"text"`
	Tone       string      `json:"tone"`
	Dot        bool        `json:"dot,omitempty"`
	Icon       string      `json:"icon,omitempty"`
	Align      string      `json:"align"`
	Tooltip    string      `json:"tooltip,omitempty"`
	Detail     *DetailView `json:"detail,omitempty"`
	Action     *ActionView `json:"action,omitempty"`
	Streaming  bool        `json:"streaming,omitempty"`
}

// Update is the transient status bar snapshot published through realtime.State.
type Update struct {
	ProjectID      string     `json:"projectId"`
	ConversationID string     `json:"conversationId"`
	Items          []ItemView `json:"items"`
	UpdatedAt      int64      `json:"updatedAt"`
	Superseded     bool       `json:"-"`
}
