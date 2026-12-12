#import "panel_darwin.m"

void quotaMenuAction(char *operation) { abort(); }
NSMenu *quota_menu_for_entries(NSArray *items) { abort(); }

// 使用进程内文本，避免读写用户剪贴板。
@interface TestEditor : NSTextView <NSWindowDelegate>
@property(copy) NSString *clip;
@end
@implementation TestEditor
- (id)windowWillReturnFieldEditor:(NSWindow *)window toObject:(id)object { return self; }
- (void)copy:(id)sender { self.clip = [self.string substringWithRange:self.selectedRange]; }
- (void)cut:(id)sender { [self copy:sender]; [self delete:sender]; }
- (void)paste:(id)sender { [self insertText:self.clip replacementRange:self.selectedRange]; }
@end

static BOOL shortcut(NSWindow *window, NSString *key, NSEventModifierFlags flags) {
    NSEvent *event = [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint
        modifierFlags:flags timestamp:0 windowNumber:window.windowNumber context:nil
        characters:key charactersIgnoringModifiers:key isARepeat:NO keyCode:0];
    return [window performKeyEquivalent:event];
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        for (Class fieldClass in @[[TideTextField class], [TideSearchField class]]) {
            NSAlert *alert = [[NSAlert alloc] init];
            NSTextField *field = [[fieldClass alloc] initWithFrame:NSMakeRect(0,0,280,24)];
            field.stringValue = @"wilson";
            alert.accessoryView = field;
            [alert layout];
            NSWindow *window = alert.window;
            TestEditor *editor = [[TestEditor alloc] initWithFrame:NSZeroRect];
            editor.fieldEditor = YES;
            window.delegate = editor;
            assert([window makeFirstResponder:field]);
            assert(field.currentEditor == editor);
            editor.selectedRange = NSMakeRange(1,0);
            assert(shortcut(window, @"a", NSEventModifierFlagCommand));
            assert(shortcut(window, @"c", NSEventModifierFlagCommand));
            assert([editor.clip isEqual:@"wilson"]);
            assert(shortcut(window, @"x", NSEventModifierFlagCommand));
            assert(editor.string.length == 0);
            editor.clip = @"潮汐 Tide";
            assert(shortcut(window, @"v", NSEventModifierFlagCommand));
            assert([editor.string isEqual:@"潮汐 Tide"]);
            assert(!shortcut(window, @"v", 0));
            assert(!shortcut(window, @"x", NSEventModifierFlagCommand | NSEventModifierFlagControl));
            assert([window makeFirstResponder:nil]);
            assert([field.stringValue isEqual:@"潮汐 Tide"]);
            assert(!shortcut(window, @"c", NSEventModifierFlagCommand));
        }
    }
    return 0;
}
