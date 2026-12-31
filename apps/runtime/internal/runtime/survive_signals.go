package runtime

import (
	"os"
	"os/signal"
)

// SurviveSignals keeps this process running when it receives the signals. It
// takes them instead of ignoring them, because every program it starts would
// inherit an ignored signal: Ctrl-C would then do nothing in a Terminal. This
// also undoes what the process itself inherited, as from nohup.
func SurviveSignals(signals ...os.Signal) {
	signal.Notify(make(chan os.Signal, 1), signals...)
}
