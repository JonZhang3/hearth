#import <AppKit/AppKit.h>
#include <node_api.h>

// A local monitor preserves AppKit's normal dragging; only an accepted double-click is consumed.
struct Watch {
  napi_env env;
  napi_ref callback;
  __weak NSWindow* window;
  id monitor;
  bool suppressMouseUp = false;
};
static void Dispose(void* data) {
  auto* watch = static_cast<Watch*>(data);
  if (watch->monitor) {
    [NSEvent removeMonitor:watch->monitor];
    watch->monitor = nil;
    napi_delete_reference(watch->env, watch->callback);
    watch->callback = nullptr;
  }
}
static napi_value Stop(napi_env env, napi_callback_info info) {
  void* data;
  napi_get_cb_info(env, info, nullptr, nullptr, nullptr, &data);
  Dispose(data);
  return nullptr;
}
static void Finalize(napi_env env, void* data, void*) {
  Dispose(data);
  napi_remove_env_cleanup_hook(env, Dispose, data);
  delete static_cast<Watch*>(data);
}
static napi_value Observe(napi_env env, napi_callback_info info) {
  size_t argc = 2;
  napi_value args[2];
  napi_get_cb_info(env, info, &argc, args, nullptr, nullptr);
  void* bytes = nullptr;
  size_t length = 0;
  napi_valuetype type;
  if (argc != 2 || napi_get_buffer_info(env, args[0], &bytes, &length) != napi_ok ||
      length != sizeof(void*) || napi_typeof(env, args[1], &type) != napi_ok || type != napi_function) {
    napi_throw_type_error(env, nullptr, "Expected a native window handle and callback");
    return nullptr;
  }
  NSView* view = (__bridge NSView*)(*static_cast<void**>(bytes));
  auto* watch = new Watch{env, nullptr, view.window, nil};
  napi_create_reference(env, args[1], 1, &watch->callback);
  watch->monitor = [NSEvent addLocalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskLeftMouseUp) handler:^NSEvent*(NSEvent* event) {
    NSWindow* window = watch->window;
    if (event.type == NSEventTypeLeftMouseUp) {
      bool suppress = watch->suppressMouseUp;
      watch->suppressMouseUp = false;
      return suppress && event.window == window ? nil : event;
    }
    watch->suppressMouseUp = false;
    if (!window || event.window != window || event.clickCount != 2 ||
        (window.styleMask & NSWindowStyleMaskFullScreen)) return event;
    // Native controls never participate, even if the HTML header overlaps their area.
    for (NSNumber* kind in @[@(NSWindowCloseButton), @(NSWindowMiniaturizeButton), @(NSWindowZoomButton)]) {
      NSButton* button = [window standardWindowButton:(NSWindowButton)kind.integerValue];
      if (button && NSPointInRect([button convertPoint:event.locationInWindow fromView:nil], button.bounds)) return event;
    }
    NSView* content = window.contentView;
    NSPoint point = [content convertPoint:event.locationInWindow fromView:nil];
    double y = content.isFlipped ? point.y : content.bounds.size.height - point.y;
    napi_handle_scope scope;
    if (napi_open_handle_scope(env, &scope) != napi_ok) return event;
    napi_value callback, receiver, args[2], result;
    napi_get_reference_value(env, watch->callback, &callback);
    napi_get_global(env, &receiver);
    napi_create_double(env, point.x, &args[0]);
    napi_create_double(env, y, &args[1]);
    bool consumed = false;
    if (napi_make_callback(env, nullptr, receiver, callback, 2, args, &result) == napi_ok)
      napi_get_value_bool(env, result, &consumed);
    else {
      bool pending = false;
      napi_is_exception_pending(env, &pending);
      if (pending) { napi_value error; napi_get_and_clear_last_exception(env, &error); napi_fatal_exception(env, error); }
    }
    napi_close_handle_scope(env, scope);
    watch->suppressMouseUp = consumed;
    return consumed ? nil : event;
  }];
  napi_add_env_cleanup_hook(env, Dispose, watch);
  napi_value stop;
  napi_create_function(env, "stop", NAPI_AUTO_LENGTH, Stop, watch, &stop);
  napi_add_finalizer(env, stop, watch, Finalize, nullptr, nullptr);
  return stop;
}
NAPI_MODULE_INIT() {
  napi_value observe;
  napi_create_function(env, "observe", NAPI_AUTO_LENGTH, Observe, nullptr, &observe);
  napi_set_named_property(env, exports, "observe", observe);
  return exports;
}
