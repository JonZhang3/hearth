#ifndef HEARTH_CEF_RENDERER_USAGE_H_
#define HEARTH_CEF_RENDERER_USAGE_H_

// Messages are exchanged by native CEF frame handlers. They are not exposed
// as JavaScript bindings.
inline constexpr char kRendererUsageRequest[] = "hearth.resource.renderer.request";
inline constexpr char kRendererUsageReply[] = "hearth.resource.renderer.reply";

#endif
