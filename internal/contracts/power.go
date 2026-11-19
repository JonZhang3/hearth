package contracts

// PowerPreferences belongs to the device, independently of Provider preferences.
// A saved opt-in never proves that the OS has accepted an inhibition request.
type PowerPreferences struct {
	PreventSleep        bool `json:"preventSleep"`
	KeepAwakeOnLidClose bool `json:"keepAwakeOnLidClose"`
}
type PowerPreferencesPatch struct {
	PreventSleep        *bool `json:"preventSleep,omitempty"`
	KeepAwakeOnLidClose *bool `json:"keepAwakeOnLidClose,omitempty"`
}
type PowerRequest struct {
	State string  `json:"state"`
	Error *string `json:"error"`
}
type PowerStatus struct {
	Revision          uint64           `json:"revision"`
	Preferences       PowerPreferences `json:"preferences"`
	Platform          string           `json:"platform"`
	WorkingAgentCount int              `json:"workingAgentCount"`
	Sleep             PowerRequest     `json:"sleep"`
	Lid               PowerRequest     `json:"lid"`
}

func ParsePowerPreferences(data []byte) (*PowerPreferences, error) {
	object := readSchemaObject(data)
	value := &PowerPreferences{PreventSleep: object.boolean("preventSleep"), KeepAwakeOnLidClose: object.boolean("keepAwakeOnLidClose")}
	for key := range object.fields {
		if key != "preventSleep" && key != "keepAwakeOnLidClose" {
			object.fail(key, "unknown power preference")
		}
	}
	return value, object.err
}
