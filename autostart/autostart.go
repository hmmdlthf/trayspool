package autostart

import "github.com/hmmdlthf/trayspool/host"

// Adapter must satisfy host.AutoStart on every OS.
var _ host.AutoStart = Adapter{}
