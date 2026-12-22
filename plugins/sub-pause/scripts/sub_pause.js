// mpvhub/sub-pause — Clean-room L1 MuJS (.js) subtitle-line auto-pause plugin for vanilla mpv (>= 0.37).
// Inspired by benjamin-v/sub-pause (MIT). Zero optionsSchema required: mpvhub scans read_options automatically!
"use strict";

var opts = {
    // Enable automatic pause at the end of each subtitle line
    "auto-pause": false,
    // Pause timing: "end" pauses as subtitle disappears, "start" pauses when a new line appears
    "pause-mode": "end",
    // Minimum subtitle duration in seconds before auto-pause triggers
    "min-duration": 0.25,
    // Highlight OSD color for status feedback
    "osd-color": "#5FA8FF",
    // Optional direct key override (recommended: use managed inputBindings in input.conf)
    "toggle-key": "",
    // Optional direct resume key override
    "resume-key": "",
};
mp.options.read_options(opts, "sub_pause");

var enabled = !!opts["auto-pause"];
var lastSubText = "";
var lastSubStart = 0;
var suppressedUntil = 0;

function publishState() {
    mp.set_property("user-data/mpvhub-sub-pause-enabled", enabled ? "yes" : "no");
    mp.set_property("user-data/mpvhub-sub-pause-mode", String(opts["pause-mode"] || "end"));
}

function nowSec() {
    return mp.get_time();
}

function onSubTextChange(_, val) {
    var text = (typeof val === "string") ? val.replace(/^\s+|\s+$/g, "") : "";
    var t = nowSec();
    if (!enabled) {
        lastSubText = text;
        return;
    }
    if (t < suppressedUntil) {
        lastSubText = text;
        return;
    }
    var mode = String(opts["pause-mode"] || "end");
    var minDur = Number(opts["min-duration"]) || 0;

    if (mode === "start") {
        if (text !== "" && text !== lastSubText) {
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", text);
        }
    } else {
        // Default "end" mode: trigger when a non-empty subtitle line finishes or changes
        if (lastSubText !== "" && text !== lastSubText && (t - lastSubStart) >= minDur) {
            mp.set_property_bool("pause", true);
            mp.set_property("user-data/mpvhub-sub-pause-last-trigger", lastSubText);
        }
    }

    if (text !== "" && text !== lastSubText) {
        lastSubStart = t;
    }
    lastSubText = text;
}

function showColoredOSD(msg, dur) {
    var hex = String(opts["osd-color"] || "").replace(/^#/, "");
    if (/^[0-9a-fA-F]{6}$/.test(hex)) {
        var bgr = hex.slice(4, 6) + hex.slice(2, 4) + hex.slice(0, 2);
        var p0 = mp.get_property("osd-ass-cc/0") || "";
        var p1 = mp.get_property("osd-ass-cc/1") || "";
        if (p0) {
            mp.osd_message(p0 + "{\\c&H" + bgr + "&}" + msg + p1, dur || 1.5);
            return;
        }
    }
    mp.osd_message(msg, dur || 1.5);
}

function toggleEnabled() {
    enabled = !enabled;
    publishState();
    showColoredOSD("Sub-Pause: " + (enabled ? "ON (" + opts["pause-mode"] + ")" : "OFF"), 1.5);
}

function resumeLine() {
    suppressedUntil = nowSec() + 0.35;
    mp.set_property_bool("pause", false);
}

mp.observe_property("sub-text", "string", onSubTextChange);
mp.register_event("file-loaded", function () {
    lastSubText = "";
    lastSubStart = nowSec();
    publishState();
});

if (opts["toggle-key"] && opts["toggle-key"] !== "") {
    mp.add_key_binding(opts["toggle-key"], "mpvhub-sub-pause-toggle", toggleEnabled);
}
if (opts["resume-key"] && opts["resume-key"] !== "") {
    mp.add_key_binding(opts["resume-key"], "mpvhub-sub-pause-resume", resumeLine);
}
mp.register_script_message("mpvhub-sub-pause-toggle", toggleEnabled);
mp.register_script_message("mpvhub-sub-pause-resume", resumeLine);
publishState();
