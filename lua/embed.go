package luabridge

import _ "embed"

// MpvhubLua is the canonical embedded vanilla mpv bridge script (lua/mpvhub.lua).
//
//go:embed mpvhub.lua
var MpvhubLua []byte
