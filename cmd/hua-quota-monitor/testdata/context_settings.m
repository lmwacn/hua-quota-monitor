// 在独立 AppKit 进程中验证实际控件和回调，不打开应用窗口。
#import "panel_darwin.m"

static NSString *action;
void quotaMenuAction(char *operation) { action = @(operation); }
NSMenu *quota_menu_for_entries(NSArray *items) { abort(); }

static NSControl *findControl(NSView *view, NSString *identifier) {
    if ([view.identifier isEqual:identifier]) return (id)view;
    for (NSView *child in view.subviews) {
        NSControl *result = findControl(child, identifier);
        if (result) return result;
    }
    return nil;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        QuotaPanelController *panel = [[QuotaPanelController alloc] initWithButton:nil];
        for (NSString *mode in @[@"smart", @"native", @"local"]) {
            BOOL local = [mode isEqual:@"local"], native = [mode isEqual:@"native"];
            for (NSNumber *busy in @[@NO, @YES]) {
                NSString *model = busy.boolValue ? [@"x" stringByPaddingToLength:96 withString:@"x" startingAtIndex:0] : @"";
                [panel updateModel:@{@"panel":@{@"compression_mode":mode, @"compression_model":model,
                    @"takeover":@{@"busy":busy}, @"accounts":@[], @"address":@"http://localhost"}}];
                NSView *routes = [panel makeRoutes];
                assert(!findControl(routes, @"gateway-compression"));
                assert(!findControl(routes, @"compression-model"));
                NSView *settings = [panel makeSettings];
                NSButton *edit = (id)findControl(settings, @"compression-model");
                assert(!!edit == (!native && !local));
                if (edit) {
                    assert(edit.enabled == !busy.boolValue);
                    assert([edit.accessibilityValue isEqual:model.length ? model : @"跟随当前模型"]);
                }
                for (NSString *value in @[@"native", @"local"]) {
                    BOOL on = [mode isEqual:value];
                    NSString *identifier = [@"gateway-compression:" stringByAppendingString:on ? @"smart" : value];
                    NSSwitch *toggle = (id)findControl(settings, identifier);
                    assert(toggle && toggle.state == on);
                    assert(toggle.enabled == (!busy.boolValue && (on || [mode isEqual:@"smart"])));
                    if (toggle.enabled) {
                        toggle.state = !on;
                        [toggle sendAction:toggle.action to:toggle.target];
                        assert([action isEqual:identifier] && toggle.state == on);
                    }
                }
            }
        }
        [panel release];
    }
    return 0;
}
