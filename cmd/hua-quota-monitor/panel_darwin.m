#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 342;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 40;
static const CGFloat AccountsHeightLimit = 356;
static const CGFloat RowHeight = 48;
@interface QuotaPanelView : NSView
@property(nonatomic, retain) NSColor *fill;
@property(nonatomic) CGFloat cornerRadius;
@end

@implementation QuotaPanelView
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)dirtyRect {
    if (_fill) {
        [_fill setFill];
        [[NSBezierPath bezierPathWithRoundedRect:self.bounds
                                        xRadius:self.cornerRadius yRadius:self.cornerRadius] fill];
    }
}
- (void)dealloc {
    [_fill release];
    [super dealloc];
}
@end

static QuotaPanelView *panel_view(NSRect frame) {
    return [[[QuotaPanelView alloc] initWithFrame:frame] autorelease];
}

static NSTextField *label(NSView *parent, NSString *text, NSRect frame, NSFont *font,
                         NSColor *color) {
    NSTextField *field = [NSTextField labelWithString:text ?: @""];
    field.frame = frame;
    field.font = font;
    field.textColor = color;
    field.lineBreakMode = NSLineBreakByTruncatingTail;
    field.usesSingleLineMode = YES;
    field.toolTip = text;
    [parent addSubview:field];
    return field;
}

static NSButton *button(NSView *parent, NSString *title, NSRect frame, id target, SEL action) {
    NSButton *control = [NSButton buttonWithTitle:title target:target action:action];
    control.frame = frame;
    control.bezelStyle = NSBezelStyleRounded;
    [parent addSubview:control];
    return control;
}

static NSButton *toolbar_button(NSView *parent, NSString *symbol, NSString *title,
                                CGFloat x, id target, SEL action) {
    NSImage *icon = [NSImage imageWithSystemSymbolName:symbol accessibilityDescription:title];
    icon.size = NSMakeSize(14, 14);
    NSButton *control = [NSButton buttonWithImage:icon target:target action:action];
    control.frame = NSMakeRect(x, 8, 27, 25);
    control.bordered = NO;
    control.toolTip = title;
    control.accessibilityLabel = title;
    [parent addSubview:control];
    return control;
}

static NSColor *window_color(NSDictionary *window) {
    NSString *level = window[@"level"];
    if ([level isEqualToString:@"low"]) return NSColor.systemRedColor;
    if ([level isEqualToString:@"caution"]) return NSColor.systemOrangeColor;
    return NSColor.controlAccentColor;
}

static void quota_meter(NSView *row, NSDictionary *window, CGFloat x, CGFloat width, BOOL showTitle) {
    NSString *value = window[@"remaining"] ?: @"暂无";
    NSString *reset = window[@"reset"];
    NSString *name = window[@"label"];
    if ([name isEqualToString:@"周额度"]) name = @"本周";
    if ([name isEqualToString:@"月额度"]) name = @"本月";
    if (showTitle) {
        label(row, name, NSMakeRect(x, 8, width - 29, 15),
              [NSFont systemFontOfSize:9 weight:NSFontWeightMedium], NSColor.secondaryLabelColor).toolTip = window[@"label"];
        NSTextField *remaining = label(row, value, NSMakeRect(x + width - 34, 6, 34, 18),
                                      [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightSemibold],
                                      NSColor.labelColor);
        remaining.alignment = NSTextAlignmentRight;
        remaining.accessibilityLabel = [NSString stringWithFormat:@"%@剩余 %@", window[@"label"], value];
    }
    CGFloat barY = showTitle ? 25 : 5;
    QuotaPanelView *track = panel_view(NSMakeRect(x, barY, width, 3));
    track.fill = [NSColor.labelColor colorWithAlphaComponent:0.11];
    track.cornerRadius = 1.5;
    track.accessibilityElement = NO;
    [row addSubview:track];
    CGFloat fillWidth = width * [window[@"fraction"] doubleValue];
    if (fillWidth > 0) {
        QuotaPanelView *fill = panel_view(NSMakeRect(0, 0, fillWidth, 3));
        fill.fill = window_color(window);
        fill.cornerRadius = 1.5;
        fill.accessibilityElement = NO;
        [track addSubview:fill];
    }
    if (reset.length) {
        NSTextField *time = label(row, [reset stringByAppendingString:@" 重置"], NSMakeRect(x, barY + 7, width, 14),
                                  [NSFont monospacedDigitSystemFontOfSize:9 weight:NSFontWeightRegular],
                                  NSColor.secondaryLabelColor);
        time.toolTip = [reset stringByAppendingString:@" 重置"];
    }
}

static NSArray *quota_windows(NSDictionary *account) {
    NSMutableArray *windows = [NSMutableArray array];
    if (account[@"five_hour"]) [windows addObject:account[@"five_hour"]];
    if (account[@"weekly"]) [windows addObject:account[@"weekly"]];
    [windows addObjectsFromArray:account[@"other"] ?: @[]];
    return windows;
}

@interface QuotaPanelController () <NSPopoverDelegate> {
    NSStatusBarButton *_button;
    NSPopover *_popover;
    NSDictionary *_model;
    NSScrollView *_scroll;
    id _localMonitor;
    id _globalMonitor;
    BOOL _trackingMenu;
    NSString *_expanded;
    BOOL _userChoseRow;
}
- (NSView *)makeContent;
@end

@implementation QuotaPanelController

- (instancetype)initWithButton:(NSStatusBarButton *)statusButton {
    self = [super init];
    if (!self) return nil;
    _button = statusButton;
    _button.target = self;
    _button.action = @selector(toggle:);
    [_button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
    _button.toolTip = @"查看所有账号额度";
    return self;
}

- (void)dealloc {
    [self stopOutsideMonitoring];
    [_expanded release];
    _popover.delegate = nil;
    [_popover close];
    [_popover release];

    [_model release];
    [super dealloc];
}

- (void)updateModel:(NSDictionary *)model {
    if (_model != model) {
        [_model release];
        _model = [model retain];
    }
    if (_popover.shown && !_trackingMenu) [self rebuild];
}

- (void)showMenu:(NSArray *)entries from:(NSView *)sender {
    NSMenu *menu = quota_menu_for_entries(entries);
    _trackingMenu = YES;
    [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, 0) inView:sender];
    _trackingMenu = NO;
    if (_popover.shown && !_trackingMenu) [self rebuild];
}

- (NSEvent *)handleLocalEvent:(NSEvent *)event {
    if (!_popover.shown || _trackingMenu) return event;
    NSWindow *panelWindow = _popover.contentViewController.view.window;
    if (event.type == NSEventTypeKeyDown) {
        if (event.keyCode == 53 && event.window == panelWindow) {
            [_popover close];
            return nil;
        }
    } else if (event.window != panelWindow && event.window != _button.window) {
        [_popover close];
    }
    return event;
}

- (void)dismissFromOutside {
    if (_popover.shown && !_trackingMenu) [_popover close];
}

- (void)startOutsideMonitoring {
    if (_localMonitor || _globalMonitor) return;
    NSEventMask clicks = NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown | NSEventMaskOtherMouseDown;
    __block QuotaPanelController *controller = self;
    _localMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:clicks | NSEventMaskKeyDown
        handler:^NSEvent *(NSEvent *event) { return [controller handleLocalEvent:event]; }];
    _globalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:clicks
        handler:^(NSEvent *event) { [controller dismissFromOutside]; }];
}

- (void)stopOutsideMonitoring {
    if (_localMonitor) [NSEvent removeMonitor:_localMonitor];
    if (_globalMonitor) [NSEvent removeMonitor:_globalMonitor];
    _localMonitor = nil;
    _globalMonitor = nil;
}

- (void)popoverDidClose:(NSNotification *)notification {
    [self stopOutsideMonitoring];
    [_expanded release];
    _expanded = nil;
    _scroll = nil;
    _userChoseRow = NO;
}

- (void)toggle:(NSStatusBarButton *)sender {
    if (NSApp.currentEvent.type == NSEventTypeRightMouseUp) {
        [_popover close];
        [self showMenu:_model[@"items"] from:sender];
        return;
    }
    if (_popover.shown) {
        [_popover close];
        return;
    }
    if (!_popover) {
        _popover = [[NSPopover alloc] init];
        _popover.behavior = NSPopoverBehaviorApplicationDefined;
        _popover.animates = NO;
        _popover.delegate = self;
        _popover.contentViewController = [[[NSViewController alloc] init] autorelease];
    }
    [self rebuild];
    [_popover showRelativeToRect:sender.bounds ofView:sender preferredEdge:NSRectEdgeMinY];
    if (_popover.shown) [self startOutsideMonitoring];
}

- (void)refresh:(NSButton *)sender {
    quotaMenuAction("refresh");
}

- (NSArray *)accounts {
    return _model[@"panel"][@"accounts"] ?: @[];
}

- (NSDictionary *)expandedAccount {
    for (NSDictionary *account in self.accounts) {
        if ([account[@"name"] isEqualToString:_expanded]) return account;
    }
    return nil;
}

- (void)manage:(NSButton *)sender {
    [self showMenu:_model[@"panel"][@"settings"] from:sender];
}

- (void)addAccount:(NSButton *)sender {
    [self showMenu:_model[@"panel"][@"additions"] from:sender];
}

- (void)expand:(NSButton *)sender {
    NSString *next = [_expanded isEqualToString:sender.identifier] ? nil : [sender.identifier copy];
    [_expanded release];
    _expanded = next;
    _userChoseRow = YES;
    [self rebuild];
    for (NSView *row in _scroll.documentView.subviews) {
        if ([row.identifier isEqualToString:_expanded]) {
            [row scrollRectToVisible:NSMakeRect(0, 0, NSWidth(row.frame),
                MIN(NSHeight(row.frame), NSHeight(_scroll.contentView.bounds)))];
            break;
        }
    }
}

- (void)performAccountAction:(NSButton *)sender {
    NSString *action = [[sender.identifier copy] autorelease];
    [_popover close];
    quotaMenuAction((char *)action.UTF8String);
}

- (void)more:(NSButton *)sender {
    NSDictionary *account = self.expandedAccount;
    NSMutableArray *entries = [NSMutableArray arrayWithArray:account[@"detail"] ?: @[]];
    [entries addObject:@{@"separator":@YES}];
    for (NSDictionary *entry in account[@"actions"]) {
        NSString *action = entry[@"action"];
        if (!action || [action hasPrefix:@"activate:"]) continue;
        if ([account[@"auth_required"] boolValue] && [action hasPrefix:@"reauthorize:"]) continue;
        [entries addObject:entry];
    }
    [self showMenu:entries from:sender];
}

- (void)rebuild {
    if (_expanded && !self.expandedAccount) {
        [_expanded release];
        _expanded = nil;
        _userChoseRow = NO;
    }
    if (!_userChoseRow && !_expanded) {
        for (NSDictionary *account in self.accounts) {
            if ([account[@"active"] boolValue]) {
                _expanded = [account[@"name"] copy];
                break;
            }
        }
    }
    CGFloat offset = _scroll.contentView.bounds.origin.y;
    NSView *content = [self makeContent];
    _popover.contentViewController.view = content;
    _popover.contentSize = content.frame.size;
    CGFloat limit = MAX(0, NSHeight(_scroll.documentView.frame) - NSHeight(_scroll.contentView.bounds));
    [_scroll.contentView scrollToPoint:NSMakePoint(0, MIN(offset, limit))];
    [_scroll reflectScrolledClipView:_scroll.contentView];
}

- (CGFloat)addDetails:(NSDictionary *)account toRow:(NSView *)row {
    CGFloat width = NSWidth(row.frame);
    CGFloat y = RowHeight - 3;
    NSArray *windows = quota_windows(account);
    for (NSUInteger index = 0; index < windows.count; index += 2) {
        BOOL pair = index + 1 < windows.count;
        CGFloat full = width - 32;
        CGFloat meterWidth = pair ? (full - 16) / 2 : full;
        NSView *meters = panel_view(NSMakeRect(0, y, width, 48));
        quota_meter(meters, windows[index], 16, meterWidth, windows.count > 1);
        if (pair) quota_meter(meters, windows[index + 1], 32 + meterWidth, meterWidth, YES);
        [row addSubview:meters];
        y += windows.count == 1 ? 28 : 48;
    }
    CGFloat x = 14;
    for (NSDictionary *entry in account[@"actions"]) {
        NSString *action = entry[@"action"];
        NSString *title;
        if ([action hasPrefix:@"activate:"]) title = @"切换到此账号";
        else if ([action hasPrefix:@"reauthorize:"] && [account[@"auth_required"] boolValue]) title = @"重新授权…";
        else continue;
        NSButton *control = button(row, title, NSMakeRect(x, y, 94, 24), self, @selector(performAccountAction:));
        control.identifier = action;
        control.controlSize = NSControlSizeSmall;
        x += 98;
    }
    NSString *cards = account[@"card_hint"];
    if (cards.length && x == 14) {
        label(row, cards, NSMakeRect(x, y + 5, width - 65, 16),
              [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
    }
    NSButton *more = button(row, @"•••", NSMakeRect(width - 44, y, 32, 24), self, @selector(more:));
    more.bordered = NO;
    more.accessibilityLabel = @"账号详情与更多操作";
    more.toolTip = more.accessibilityLabel;
    return y + 29;
}

- (NSView *)makeContent {
    NSDictionary *panel = _model[@"panel"];
    CGFloat width = PanelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, width, 0));
    CGFloat y = 0;
    for (NSDictionary *account in self.accounts) {
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, width, RowHeight));
        row.identifier = account[@"name"];
        BOOL expanded = [_expanded isEqualToString:row.identifier];
        NSString *name = account[@"label"];
        NSMutableArray *meta = [NSMutableArray array];
        if ([account[@"plan"] length]) [meta addObject:account[@"plan"]];
        if ([account[@"active"] boolValue]) [meta addObject:@"当前登录"];
        if ([account[@"selected"] boolValue] && ![account[@"active"] boolValue]) [meta addObject:@"顶栏"];
        if ([account[@"cached"] boolValue]) [meta addObject:@"缓存"];
        if ([account[@"auth_required"] boolValue]) [meta addObject:@"需重新授权"];
        NSString *subtitle = [meta componentsJoinedByString:@" · "];
        label(row, expanded ? @"⌄" : @"›", NSMakeRect(4, 13, 14, 20),
              [NSFont systemFontOfSize:14], NSColor.secondaryLabelColor);
        label(row, name, NSMakeRect(21, subtitle.length ? 5 : 14, width - 145, 20),
              [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold], NSColor.labelColor);
        label(row, subtitle, NSMakeRect(21, 26, width - 29, 16),
              [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        NSDictionary *window = account[@"weekly"] ?: account[@"five_hour"] ?: [account[@"other"] firstObject];
        NSString *period = window[@"label"];
        if ([period isEqualToString:@"周额度"]) period = @"本周";
        if ([period isEqualToString:@"月额度"]) period = @"本月";
        NSString *summary = window ? [NSString stringWithFormat:@"%@剩余 %@", period, window[@"remaining"]] :
            ([account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度");
        NSTextField *value = label(row, summary, NSMakeRect(width - 123, 8, 117, 18),
              [NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightMedium], NSColor.labelColor);
        value.alignment = NSTextAlignmentRight;
        NSButton *hit = button(row, @"", row.bounds, self, @selector(expand:));
        hit.bordered = NO;
        hit.identifier = row.identifier;
        hit.accessibilityLabel = [NSString stringWithFormat:@"%@，%@，%@，%@", name, subtitle, summary,
                                  expanded ? @"收起详情" : @"展开详情"];
        if (expanded) [row setFrameSize:NSMakeSize(width, [self addDetails:account toRow:row])];
        [document addSubview:row];
        y += NSHeight(row.frame);
        QuotaPanelView *line = panel_view(NSMakeRect(7, y, width - 14, 1));
        line.fill = NSColor.separatorColor;
        [document addSubview:line];
        y += 1;
    }
    if (!self.accounts.count) {
        label(document, @"暂无监控账号", NSMakeRect(10, 15, width - 20, 20),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    }
    [document setFrameSize:NSMakeSize(width, y)];
    CGFloat displayHeight = MIN(y, AccountsHeightLimit);
    CGFloat footerY = AccountsTop + displayHeight;
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, PanelWidth, footerY + 34));
    label(content, @"Codex 额度", NSMakeRect(PanelInset + 3, 10, 160, 21),
          [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", PanelWidth - 67,
                                      self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    toolbar_button(content, @"gearshape", @"设置", PanelWidth - 39, self, @selector(manage:));
    _scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(PanelInset, AccountsTop, width, displayHeight)] autorelease];
    _scroll.drawsBackground = NO;
    _scroll.hasVerticalScroller = y > displayHeight;
    _scroll.scrollerStyle = NSScrollerStyleOverlay;
    _scroll.autohidesScrollers = YES;
    _scroll.documentView = document;
    [content addSubview:_scroll];
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) status = @"正在刷新…";
    else if ([panel[@"updated"] length]) status = [@"更新于 " stringByAppendingString:panel[@"updated"]];
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分查询失败"];
    else if (self.accounts.count && ![panel[@"active"] length]) status = [status stringByAppendingString:@" · 当前登录未匹配"];
    label(content, status, NSMakeRect(PanelInset + 3, footerY + 9, width - 90, 16),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
    button(content, @"添加账号…", NSMakeRect(PanelWidth - PanelInset - 82, footerY + 5, 82, 24),
           self, @selector(addAccount:));
    return content;
}

@end
