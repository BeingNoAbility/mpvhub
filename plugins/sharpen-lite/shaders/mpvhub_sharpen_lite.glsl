//!DESC mpvhub Lightweight Adaptive Unsharp Mask (sharpen stage)
//!HOOK MAIN
//!BIND HOOKED

// Clean-room lightweight contrast-adaptive sharpen shader for mpv (>= 0.37).
// Registered in mpv-pkg v1 at stage: "sharpen" so it always executes AFTER upscalers.
#define STRENGTH 0.35
#define CLAMP_LIMIT 0.08

vec4 hook() {
    vec4 c = HOOKED_texOff(vec2(0.0, 0.0));
    vec4 n = HOOKED_texOff(vec2(0.0, -1.0));
    vec4 s = HOOKED_texOff(vec2(0.0,  1.0));
    vec4 w = HOOKED_texOff(vec2(-1.0, 0.0));
    vec4 e = HOOKED_texOff(vec2( 1.0, 0.0));

    vec3 blur = (n.rgb + s.rgb + w.rgb + e.rgb) * 0.25;
    vec3 detail = c.rgb - blur;
    vec3 sharpened = c.rgb + clamp(detail * STRENGTH, -CLAMP_LIMIT, CLAMP_LIMIT);
    return vec4(clamp(sharpened, 0.0, 1.0), c.a);
}
