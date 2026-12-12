#import <AppKit/AppKit.h>
#include <stdlib.h>
#include "native.h"
#include "panel.h"
#include "_cgo_export.h"

static NSStatusItem *statusItem;
static QuotaPanelController *panel;
static NSString *const DesktopBundle = @"com.openai.codex";
static NSString *const BalancePreference = @"huaQuotaShowMenubarBalance";

@interface QuotaMenuTarget : NSObject
- (void)select:(NSMenuItem *)sender;
@end

@implementation QuotaMenuTarget
- (void)select:(NSMenuItem *)sender {
    NSString *action = sender.representedObject;
    if ([action isEqualToString:@"show-routes"]) {
        dispatch_async(dispatch_get_main_queue(), ^{ [panel showRoutes]; });
        return;
    }
    if (action) quotaMenuAction((char *)action.UTF8String);
}
@end

static QuotaMenuTarget *target;

static NSString *string(const char *value) {
    return value ? [NSString stringWithUTF8String:value] : @"";
}

NSMenu *quota_menu_for_entries(NSArray *items) {
    NSMenu *menu = [[NSMenu alloc] initWithTitle:@""];
    menu.autoenablesItems = NO;
    for (NSDictionary *entry in items) {
        if ([entry[@"separator"] boolValue]) {
            [menu addItem:NSMenuItem.separatorItem];
            continue;
        }
        NSString *action = entry[@"action"];
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:entry[@"title"] ?: @""
            action:action ? @selector(select:) : nil keyEquivalent:@""];
        NSString *symbol = entry[@"symbol"];
        if (symbol) item.image = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:nil];
        item.target = target;
        item.representedObject = action;
        item.toolTip = entry[@"tooltip"];
        if (entry[@"children"]) item.submenu = quota_menu_for_entries(entry[@"children"]);
        item.enabled = action || item.submenu;
        if ([entry[@"checked"] boolValue]) item.state = NSControlStateValueOn;
        [menu addItem:item];
        [item release];
    }
    return [menu autorelease];
}

void run_menu(const void *icon_data, size_t icon_size, const void *app_icon_data, size_t app_icon_size) {
    @autoreleasepool {
        NSApplication *app = NSApplication.sharedApplication;
        [app setActivationPolicy:NSApplicationActivationPolicyAccessory];
        target = [[QuotaMenuTarget alloc] init];
        statusItem = [[NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength] retain];
        NSData *data = [NSData dataWithBytes:icon_data length:icon_size];
        NSImage *icon = [[[NSImage alloc] initWithData:data] autorelease];
        NSData *appIconData = [NSData dataWithBytes:app_icon_data length:app_icon_size];
        app.applicationIconImage = [[[NSImage alloc] initWithData:appIconData] autorelease];
        icon.size = NSMakeSize(18, 18);
        icon.template = YES;
        icon.accessibilityDescription = @"Tide";
        statusItem.button.image = icon;
        statusItem.button.imagePosition = NSImageLeft;
        statusItem.button.title = @"…";
        panel = [[QuotaPanelController alloc] initWithButton:statusItem.button];
        [app run];
        [panel release];
    }
}

void update_menu(const char *json) {
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:json length:strlen(json)];
        dispatch_async(dispatch_get_main_queue(), ^{
            NSDictionary *model = [NSJSONSerialization JSONObjectWithData:data options:0 error:NULL];
            statusItem.button.title = model[@"title"] ?: @"—";
            [panel updateModel:model];
        });
    }
}

static NSAlert *alert(NSString *title, NSString *message) {
    [NSApplication.sharedApplication activateIgnoringOtherApps:YES];
    NSAlert *dialog = [[NSAlert alloc] init];
    dialog.icon = NSApp.applicationIconImage;
    dialog.messageText = title;
    dialog.informativeText = message;
    return [dialog autorelease];
}

void show_message(const char *title, const char *message) {
    @autoreleasepool {
        NSString *heading = string(title);
        NSString *detail = string(message);
        dispatch_async(dispatch_get_main_queue(), ^{
            NSAlert *dialog = alert(heading, detail);
            [dialog addButtonWithTitle:@"好"];
            [dialog runModal];
        });
    }
}

int confirm_action(const char *title, const char *message) {
    NSAlert *dialog = alert(string(title), string(message));
    [[dialog addButtonWithTitle:@"确认"] setKeyEquivalent:@""];
    [[dialog addButtonWithTitle:@"取消"] setKeyEquivalent:@"\e"];
    return [dialog runModal] == NSAlertFirstButtonReturn;
}

int confirm_restart_desktop_server(void) {
    __block int accepted = 0;
    void (^show)(void) = ^{
        NSAlert *dialog = alert(@"Codex 还有任务在运行",
            @"重启后台会中断正在运行的任务，Codex 窗口会保持打开。切换后可回到原对话继续。");
        [[dialog addButtonWithTitle:@"重启后台并切换"] setKeyEquivalent:@""];
        [[dialog addButtonWithTitle:@"取消"] setKeyEquivalent:@"\e"];
        accepted = [dialog runModal] == NSAlertFirstButtonReturn;
    };
    if (NSThread.isMainThread) show();
    else dispatch_sync(dispatch_get_main_queue(), show);
    return accepted;
}

char *read_text(const char *title, const char *initial) {
    NSAlert *dialog = alert(string(title), @"");
    NSTextField *field = [[TideTextField alloc] initWithFrame:NSMakeRect(0, 0, 280, 24)];
    field.stringValue = string(initial);
    field.accessibilityLabel = dialog.messageText;
    dialog.accessoryView = field;
    [dialog.window setInitialFirstResponder:field];
    [field release];
    [dialog addButtonWithTitle:@"确认"];
    [dialog addButtonWithTitle:@"取消"];
    if ([dialog runModal] != NSAlertFirstButtonReturn) return NULL;
    return strdup(field.stringValue.UTF8String);
}

char *choose_auth_file(void) {
    [NSApplication.sharedApplication activateIgnoringOtherApps:YES];
    NSOpenPanel *dialog = NSOpenPanel.openPanel;
    dialog.message = @"选择 Codex 的 auth.json";
    dialog.canChooseFiles = YES;
    dialog.canChooseDirectories = NO;
    dialog.allowsMultipleSelection = NO;
    return [dialog runModal] == NSModalResponseOK ? strdup(dialog.URL.path.UTF8String) : NULL;
}

void show_file(const char *path) {
    @autoreleasepool {
        NSURL *url = [NSURL fileURLWithPath:string(path)];
        dispatch_async(dispatch_get_main_queue(), ^{
            [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[url]];
        });
    }
}

void show_authorization_url(const char *url) {
    @autoreleasepool {
        NSString *address = string(url);
        dispatch_async(dispatch_get_main_queue(), ^{
            NSAlert *dialog = alert(@"ChatGPT 网页授权", @"在浏览器中完成登录后，菜单栏会自动更新账号。");
            [dialog addButtonWithTitle:@"打开默认浏览器"];
            [dialog addButtonWithTitle:@"复制链接"];
            [dialog addButtonWithTitle:@"取消授权"];
            switch ([dialog runModal]) {
            case NSAlertFirstButtonReturn:
                [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:address]];
                break;
            case NSAlertSecondButtonReturn:
                [NSPasteboard.generalPasteboard clearContents];
                [NSPasteboard.generalPasteboard setString:address forType:NSPasteboardTypeString];
                break;
            default:
                quotaMenuAction("cancel-login");
            }
        });
    }
}

static NSUserDefaults *preferences(void) {
    return [[[NSUserDefaults alloc] initWithSuiteName:@"com.xiaomeng.hua-quota-monitor"] autorelease];
}

int show_balance(void) {
    @autoreleasepool {
        NSUserDefaults *store = preferences();
        return [store objectForKey:BalancePreference] == nil || [store boolForKey:BalancePreference];
    }
}

void save_balance(int show) {
    @autoreleasepool {
        [preferences() setBool:show forKey:BalancePreference];
    }
}

char *desktop_apps(void) {
    @autoreleasepool {
        NSMutableArray *apps = [NSMutableArray array];
        for (NSRunningApplication *app in
             [NSRunningApplication runningApplicationsWithBundleIdentifier:DesktopBundle]) {
            if (app.bundleURL.path) {
                [apps addObject:@{@"pid": @(app.processIdentifier), @"bundle": app.bundleURL.path}];
            }
        }
        NSData *data = [NSJSONSerialization dataWithJSONObject:apps options:0 error:NULL];
        NSString *json = [[[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding] autorelease];
        return json ? strdup(json.UTF8String) : NULL;
    }
}

int quit_desktop_wait(int pid) {
    @autoreleasepool {
        NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
        if (!app) return 1;
        if (![app.bundleIdentifier isEqualToString:DesktopBundle] || ![app terminate]) return 0;
        for (int i = 0; i < 40 && !app.terminated; i++)
            [NSThread sleepForTimeInterval:0.25];
        return app.terminated;
    }
}

void open_desktop(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        NSURL *url = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:DesktopBundle];
        if (!url || ![NSWorkspace.sharedWorkspace openURL:url]) {
            NSAlert *dialog = alert(@"登录文件已更新", @"请手动打开 ChatGPT。");
            [dialog addButtonWithTitle:@"好"];
            [dialog runModal];
        }
    });
}

void quit_menu(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        [NSApplication.sharedApplication terminate:nil];
    });
}
