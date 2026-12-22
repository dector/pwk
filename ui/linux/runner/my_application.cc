#include "my_application.h"

#include <flutter_linux/flutter_linux.h>

#include "flutter/generated_plugin_registrant.h"

struct _MyApplication {
  GtkApplication parent_instance;
  char** dart_entrypoint_arguments;
};

G_DEFINE_TYPE(MyApplication, my_application, GTK_TYPE_APPLICATION)

// Called when first Flutter frame received.
static void first_frame_cb(MyApplication* self, FlView* view) {
  gtk_widget_show(gtk_widget_get_toplevel(GTK_WIDGET(view)));
}

struct WindowChrome {
  GtkWindow* window;
  int x = 0;
  int y = 0;
  guint32 time = GDK_CURRENT_TIME;
};

// A platform message arrives after GTK has dispatched the original event.
// Capture its root coordinates and timestamp before Flutter handles it.
static void record_window_press(GtkGestureMultiPress* gesture, gint, gdouble,
                                gdouble, WindowChrome* chrome) {
  const GdkEvent* event =
      gtk_gesture_get_last_event(GTK_GESTURE(gesture), nullptr);
  gdouble x, y;
  if (event != nullptr && gdk_event_get_root_coords(event, &x, &y)) {
    chrome->x = static_cast<int>(x);
    chrome->y = static_cast<int>(y);
    chrome->time = gdk_event_get_time(event);
  }
}

static void window_method_call(FlMethodChannel*, FlMethodCall* call,
                               gpointer user_data) {
  auto* chrome = static_cast<WindowChrome*>(user_data);
  const gchar* method = fl_method_call_get_name(call);
  if (g_str_equal(method, "drag")) {
    gtk_window_begin_move_drag(chrome->window, 1, chrome->x, chrome->y,
                               chrome->time);
  } else if (g_str_equal(method, "resize")) {
    gtk_window_begin_resize_drag(chrome->window, GDK_WINDOW_EDGE_SOUTH_EAST, 1,
                                 chrome->x, chrome->y, chrome->time);
  } else if (g_str_equal(method, "close")) {
    fl_method_call_respond_success(call, nullptr, nullptr);
    gtk_window_close(chrome->window);
    return;
  } else {
    fl_method_call_respond_not_implemented(call, nullptr);
    return;
  }
  fl_method_call_respond_success(call, nullptr, nullptr);
}

static gboolean close_on_shortcut(GtkEventControllerKey*, guint key, guint,
                                  GdkModifierType modifiers, GtkWindow* window) {
  if (key == GDK_KEY_q &&
      (modifiers & gtk_accelerator_get_default_mod_mask()) == GDK_CONTROL_MASK) {
    gtk_window_close(window);
    return TRUE;
  }
  return FALSE;
}

static void register_window_chrome(FlView* view, GtkWindow* window) {
  auto* chrome = new WindowChrome{window};
  g_object_set_data_full(G_OBJECT(window), "pwk-chrome", chrome,
                         [](gpointer data) {
                           delete static_cast<WindowChrome*>(data);
                         });
  GtkGesture* press = gtk_gesture_multi_press_new(GTK_WIDGET(window));
  g_object_set_data_full(G_OBJECT(window), "pwk-window-press", press,
                         g_object_unref);
  gtk_gesture_single_set_button(GTK_GESTURE_SINGLE(press), 1);
  gtk_event_controller_set_propagation_phase(GTK_EVENT_CONTROLLER(press),
                                             GTK_PHASE_CAPTURE);
  g_signal_connect(press, "pressed", G_CALLBACK(record_window_press), chrome);

  GtkEventController* keys = gtk_event_controller_key_new(GTK_WIDGET(window));
  g_object_set_data_full(G_OBJECT(window), "pwk-window-keys", keys,
                         g_object_unref);
  gtk_event_controller_set_propagation_phase(keys, GTK_PHASE_CAPTURE);
  g_signal_connect(keys, "key-pressed", G_CALLBACK(close_on_shortcut), window);

  g_autoptr(FlStandardMethodCodec) codec = fl_standard_method_codec_new();
  FlMethodChannel* channel = fl_method_channel_new(
      fl_engine_get_binary_messenger(fl_view_get_engine(view)), "pwk/window",
      FL_METHOD_CODEC(codec));
  g_object_set_data_full(G_OBJECT(window), "pwk-window-channel", channel,
                         g_object_unref);
  fl_method_channel_set_method_call_handler(channel, window_method_call, chrome,
                                            nullptr);
}

// Implements GApplication::activate.
static void my_application_activate(GApplication* application) {
  MyApplication* self = MY_APPLICATION(application);

  GtkWindow* window =
      GTK_WINDOW(gtk_application_window_new(GTK_APPLICATION(application)));
  gtk_window_set_default_size(window, 800, 600);
  gtk_widget_set_size_request(GTK_WIDGET(window), 350, 300);
  gtk_window_set_decorated(window, FALSE);
  gtk_window_set_title(window, "PWK");

  g_autoptr(FlDartProject) project = fl_dart_project_new();
  fl_dart_project_set_dart_entrypoint_arguments(
      project, self->dart_entrypoint_arguments);

  FlView* view = fl_view_new(project);
  GdkRGBA background_color;
  // Background defaults to black, override it here if necessary, e.g. #00000000
  // for transparent.
  gdk_rgba_parse(&background_color, "#111214");
  fl_view_set_background_color(view, &background_color);
  gtk_widget_show(GTK_WIDGET(view));
  gtk_container_add(GTK_CONTAINER(window), GTK_WIDGET(view));

  // Show the window when Flutter renders.
  // Requires the view to be realized so we can start rendering.
  g_signal_connect_swapped(view, "first-frame", G_CALLBACK(first_frame_cb),
                           self);
  gtk_widget_realize(GTK_WIDGET(view));

  fl_register_plugins(FL_PLUGIN_REGISTRY(view));
  register_window_chrome(view, window);

  gtk_widget_grab_focus(GTK_WIDGET(view));
}

// Implements GApplication::local_command_line.
static gboolean my_application_local_command_line(GApplication* application,
                                                  gchar*** arguments,
                                                  int* exit_status) {
  MyApplication* self = MY_APPLICATION(application);
  // Strip out the first argument as it is the binary name.
  self->dart_entrypoint_arguments = g_strdupv(*arguments + 1);

  g_autoptr(GError) error = nullptr;
  if (!g_application_register(application, nullptr, &error)) {
    g_warning("Failed to register: %s", error->message);
    *exit_status = 1;
    return TRUE;
  }

  g_application_activate(application);
  *exit_status = 0;

  return TRUE;
}

// Implements GApplication::startup.
static void my_application_startup(GApplication* application) {
  // MyApplication* self = MY_APPLICATION(object);

  // Perform any actions required at application startup.

  G_APPLICATION_CLASS(my_application_parent_class)->startup(application);
}

// Implements GApplication::shutdown.
static void my_application_shutdown(GApplication* application) {
  // MyApplication* self = MY_APPLICATION(object);

  // Perform any actions required at application shutdown.

  G_APPLICATION_CLASS(my_application_parent_class)->shutdown(application);
}

// Implements GObject::dispose.
static void my_application_dispose(GObject* object) {
  MyApplication* self = MY_APPLICATION(object);
  g_clear_pointer(&self->dart_entrypoint_arguments, g_strfreev);
  G_OBJECT_CLASS(my_application_parent_class)->dispose(object);
}

static void my_application_class_init(MyApplicationClass* klass) {
  G_APPLICATION_CLASS(klass)->activate = my_application_activate;
  G_APPLICATION_CLASS(klass)->local_command_line =
      my_application_local_command_line;
  G_APPLICATION_CLASS(klass)->startup = my_application_startup;
  G_APPLICATION_CLASS(klass)->shutdown = my_application_shutdown;
  G_OBJECT_CLASS(klass)->dispose = my_application_dispose;
}

static void my_application_init(MyApplication* self) {}

MyApplication* my_application_new() {
  // Set the program name to the application ID, which helps various systems
  // like GTK and desktop environments map this running application to its
  // corresponding .desktop file. This ensures better integration by allowing
  // the application to be recognized beyond its binary name.
  g_set_prgname(APPLICATION_ID);

  return MY_APPLICATION(g_object_new(my_application_get_type(),
                                     "application-id", APPLICATION_ID, "flags",
                                     G_APPLICATION_NON_UNIQUE, nullptr));
}
