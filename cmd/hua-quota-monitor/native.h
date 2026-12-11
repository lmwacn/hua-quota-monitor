#ifndef HUA_QUOTA_NATIVE_H
#define HUA_QUOTA_NATIVE_H

#include <stddef.h>

void run_menu(const void *icon_data, size_t icon_size, const void *app_icon_data, size_t app_icon_size);
void update_menu(const char *json);
void show_message(const char *title, const char *message);
int confirm_action(const char *title, const char *message);
int confirm_restart_desktop_server(void);
char *read_text(const char *title, const char *initial);
char *choose_auth_file(void);
void show_file(const char *path);
void show_authorization_url(const char *url);
int show_balance(void);
void save_balance(int show);
char *desktop_apps(void);
int quit_desktop_wait(int pid);
void open_desktop(void);
void quit_menu(void);

#endif
