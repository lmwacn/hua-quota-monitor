#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 336;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 40;
static const CGFloat AccountsHeightLimit = 404;
static const CGFloat RowHeight = 96;
static const CGFloat TileHeight = 84;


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

@interface QuotaAccountRow : QuotaPanelView
@property(nonatomic) CGFloat collapsedHeight;
@end
@implementation QuotaAccountRow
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
    if ([level isEqualToString:@"caution"]) return NSColor.systemYellowColor;
    return NSColor.systemGreenColor;
}

@interface QuotaGauge : NSView
@property(nonatomic, retain) NSDictionary *windowData;
@end

@implementation QuotaGauge
- (void)drawRect:(NSRect)dirtyRect {
    NSNumber *fraction = self.windowData[@"fraction"];
    NSColor *color = fraction ? window_color(self.windowData) : NSColor.tertiaryLabelColor;
    CGFloat radius = (NSWidth(self.bounds) - 8) / 2;
    NSPoint center = NSMakePoint(NSMidX(self.bounds), 4);
    NSBezierPath *track = [NSBezierPath bezierPath];
    [track appendBezierPathWithArcWithCenter:center radius:radius startAngle:180 endAngle:0 clockwise:YES];
    track.lineWidth = 7;
    track.lineCapStyle = NSLineCapStyleRound;
    [[NSColor.labelColor colorWithAlphaComponent:0.10] setStroke];
    [track stroke];
    if (fraction.doubleValue > 0) {
        CGContextRef ctx = NSGraphicsContext.currentContext.CGContext;
        CGContextSaveGState(ctx);
        CGContextAddArc(ctx, center.x, center.y, radius, M_PI, M_PI * (1 - fraction.doubleValue), 1);
        CGContextSetLineWidth(ctx, track.lineWidth);
        CGContextSetLineCap(ctx, kCGLineCapRound);
        CGContextReplacePathWithStrokedPath(ctx);
        CGContextClip(ctx);
        NSColor *end = [color blendedColorWithFraction:0.63 ofColor:NSColor.systemYellowColor] ?: color;
        NSGradient *gradient = [[[NSGradient alloc] initWithStartingColor:color endingColor:end] autorelease];
        [gradient drawInRect:self.bounds angle:0];
        CGContextRestoreGState(ctx);
    }
    NSString *text = fraction ? self.windowData[@"remaining"] : @"—";
    NSDictionary *attributes = @{
        NSFontAttributeName:[NSFont monospacedDigitSystemFontOfSize:15 weight:NSFontWeightBold],
        NSForegroundColorAttributeName:fraction && [self.windowData[@"level"] isEqual:@"caution"] ? NSColor.labelColor : color
    };
    NSSize size = [text sizeWithAttributes:attributes];
    [text drawAtPoint:NSMakePoint(NSMidX(self.bounds) - size.width / 2,
                                  0) withAttributes:attributes];
}
- (void)dealloc {
    [_windowData release];
    [super dealloc];
}
@end

static void quota_meter(NSView *row, NSDictionary *window, CGFloat x, CGFloat width) {
    NSString *value = window[@"remaining"] ?: @"暂无";
    NSString *reset = window[@"reset"];
    NSString *name = window[@"label"];
    if ([name isEqualToString:@"周额度"]) name = @"本周";
    if ([name isEqualToString:@"月额度"]) name = @"本月";
    label(row, name, NSMakeRect(x, 8, width - 48, 15),
          [NSFont systemFontOfSize:9 weight:NSFontWeightMedium], NSColor.secondaryLabelColor).toolTip = window[@"label"];
    NSTextField *remaining = label(row, value, NSMakeRect(x + width - 46, 6, 46, 18),
                                  [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightSemibold],
                                  NSColor.labelColor);
    remaining.alignment = NSTextAlignmentRight;
    remaining.accessibilityLabel = [NSString stringWithFormat:@"%@剩余 %@", window[@"label"], value];
    CGFloat barY = 25;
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

static NSString *quota_tile(NSView *parent, NSDictionary *window, NSRect frame, BOOL wide, NSString *emptyCaption) {
    NSString *period = window[@"label"];
    if ([period isEqualToString:@"周额度"]) period = @"本周";
    if ([period isEqualToString:@"月额度"]) period = @"本月";
    NSString *caption = period.length ? [period stringByAppendingString:@"剩余"] : emptyCaption;
    QuotaPanelView *row = panel_view(frame);
    row.fill = [NSColor.labelColor colorWithAlphaComponent:0.047];
    row.cornerRadius = 8;
    [parent addSubview:row];
    CGFloat width = NSWidth(frame);
    QuotaGauge *ring = [[[QuotaGauge alloc] initWithFrame:NSMakeRect(wide ? width - 122 : (width - 80) / 2, wide ? 8 : 20, 80, 45)] autorelease];
    ring.windowData = window;
    ring.accessibilityElement = NO;
    [row addSubview:ring];
    label(row, caption, NSMakeRect(10, wide ? 10 : 5, wide ? width - 140 : width - 20, 18),
          [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSString *summary = window ? [NSString stringWithFormat:@"%@ %@", caption, window[@"remaining"]] : caption;
    if ([window[@"reset"] length]) {
        NSString *reset = [window[@"reset"] stringByAppendingString:@" 重置"];
        label(row, reset, NSMakeRect(wide ? 10 : 2, wide ? 33 : 66, wide ? width - 140 : width - 4, 16),
              [NSFont monospacedDigitSystemFontOfSize:10 weight:NSFontWeightRegular], NSColor.secondaryLabelColor).alignment = wide ? NSTextAlignmentLeft : NSTextAlignmentCenter;
        summary = [NSString stringWithFormat:@"%@，%@", summary, reset];
    }
    return summary;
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
    NSString *_switchTarget;
    NSPopover *_switchPopover;
    BOOL _userChoseRow;
    NSTimer *_disclosureTimer;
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
    [_disclosureTimer invalidate];
    _disclosureTimer = nil;
    [self stopOutsideMonitoring];
    [_expanded release];
    [self cancelSwitch:nil];
    _popover.delegate = nil;
    [_popover close];
    [_popover release];

    [_model release];
    [super dealloc];
}

- (void)updateModel:(NSDictionary *)model {
    if (_model != model) {
        NSString *oldTop = [self.accounts firstObject][@"name"];
        NSString *newTop = [model[@"panel"][@"accounts"] firstObject][@"name"];
        if (_scroll && newTop && ![oldTop isEqualToString:newTop]) {
            [_scroll.contentView scrollToPoint:NSZeroPoint];
        }
        [_model release];
        _model = [model retain];
    }
    if (_switchTarget) {
        BOOL available = NO;
        for (NSDictionary *account in self.accounts) {
            if ([account[@"name"] isEqualToString:_switchTarget] && ![account[@"active"] boolValue]) available = YES;
        }
        if (!available || [_model[@"panel"][@"account_busy"] boolValue]) {
            [self cancelSwitch:nil];
        }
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
        if (event.keyCode == 53 && _switchTarget) {
            [self cancelSwitch:nil];
            return nil;
        }
        if (event.keyCode == 53 && event.window == panelWindow) {
            [_popover close];
            return nil;
        }
    } else if (event.window != panelWindow && event.window != _button.window && event.window != _switchPopover.contentViewController.view.window) {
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
    [_disclosureTimer invalidate];
    _disclosureTimer = nil;
    [self stopOutsideMonitoring];
    [_expanded release];
    _expanded = nil;
    _scroll = nil;
    _userChoseRow = NO;
    [self cancelSwitch:nil];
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
        _popover.delegate = self;
        _popover.contentViewController = [[[NSViewController alloc] init] autorelease];
    }
    _popover.animates = !NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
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
    [_disclosureTimer invalidate];
    _disclosureTimer = nil;
    if (!_popover.shown || NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
        [self finishDisclosure];
        return;
    }

    NSMutableArray *startHeights = [NSMutableArray array];
    NSMutableArray *endHeights = [NSMutableArray array];
    for (QuotaAccountRow *row in _scroll.documentView.subviews) {
        if (!row.identifier) continue;
        [startHeights addObject:@(NSHeight(row.frame))];
        CGFloat height = row.collapsedHeight;
        BOOL opening = [row.identifier isEqualToString:_expanded];
        NSView *details = row.subviews.lastObject;
        if (![details.identifier isEqualToString:@"account-details"]) details = nil;
        if (opening) {
            // 快速反向点击时，沿用已经生成的详情和当前高度。
            if (!details) details = [self attachDetails:self.expandedAccount toRow:row];
            height += NSHeight(details.frame);
        }
        for (NSView *control in details.subviews) {
            if ([control isKindOfClass:NSButton.class]) [(NSButton *)control setEnabled:opening];
        }
        [endHeights addObject:@(height)];
    }
    NSTimeInterval start = NSProcessInfo.processInfo.systemUptime;
    _disclosureTimer = [NSTimer timerWithTimeInterval:1.0 / 60 repeats:YES block:^(NSTimer *timer) {
        CGFloat t = MIN(1, (NSProcessInfo.processInfo.systemUptime - start) / 0.18);
        CGFloat progress = t * t * (3 - 2 * t);
        CGFloat y = 0;
        NSUInteger i = 0;
        for (NSView *view in self->_scroll.documentView.subviews) {
            NSRect frame = view.frame;
            frame.origin.y = y;
            if (view.identifier) {
                CGFloat from = [startHeights[i] doubleValue];
                frame.size.height = from + ([endHeights[i] doubleValue] - from) * progress;
                i++;
            }
            view.frame = frame;
            y += NSHeight(frame);
        }
        NSScrollView *scroll = self->_scroll;
        NSSize size = scroll.documentView.frame.size;
        size.height = y;
        [scroll.documentView setFrameSize:size];
        CGFloat oldHeight = NSHeight(scroll.frame);
        size.height = MIN(y, AccountsHeightLimit);
        [scroll setFrameSize:size];
        scroll.hasVerticalScroller = y > size.height;
        CGFloat delta = size.height - oldHeight;
        NSView *content = self->_popover.contentViewController.view;
        for (NSView *view in content.subviews) {
            if (NSMinY(view.frame) >= AccountsTop + oldHeight - 0.1) {
                [view setFrameOrigin:NSMakePoint(NSMinX(view.frame), NSMinY(view.frame) + delta)];
            }
        }
        self->_popover.contentSize = NSMakeSize(NSWidth(content.frame), AccountsTop + size.height + 34);
        if (t >= 1) [self finishDisclosure];
    }];
    [NSRunLoop.mainRunLoop addTimer:_disclosureTimer forMode:NSRunLoopCommonModes];
}

- (void)finishDisclosure {
    [self rebuild];
    for (NSView *row in _scroll.documentView.subviews) {
        if ([row.identifier isEqualToString:_expanded]) {
            [row scrollRectToVisible:NSMakeRect(0, 0, NSWidth(row.frame),
                MIN(NSHeight(row.frame), NSHeight(_scroll.contentView.bounds)))];
            break;
        }
    }
}

- (void)positionSwitchPopover {
    if (!_switchTarget) return;
    NSView *anchor = _popover.contentViewController.view.window.contentView;
    NSString *action = [@"activate:" stringByAppendingString:_switchTarget];
    NSButton *trigger = nil;
    for (NSView *row in _scroll.documentView.subviews) {
        if (![row.identifier isEqualToString:_switchTarget]) continue;
        for (NSView *view in row.subviews) {
            if ([view isKindOfClass:NSButton.class] && [view.identifier isEqualToString:action]) {
                trigger = (NSButton *)view;
                break;
            }
        }
        break;
    }
    if (!anchor || !trigger.window || NSIsEmptyRect(trigger.visibleRect)) {
        [self cancelSwitch:nil];
        return;
    }
    // 刷新会重建按钮；用稳定的窗口视图承载锚点，每次重新换算按钮坐标。
    NSRect rect = [trigger convertRect:trigger.visibleRect toView:anchor];
    if (_switchPopover.shown) {
        _switchPopover.positioningRect = rect;
        return;
    }
    NSRect buttonOnScreen = [anchor.window convertRectToScreen:[anchor convertRect:rect toView:nil]];
    NSRect screen = anchor.window.screen.visibleFrame;
    CGFloat right = NSMaxX(screen) - NSMaxX(buttonOnScreen);
    CGFloat left = NSMinX(buttonOnScreen) - NSMinX(screen);
    CGFloat requiredWidth = _switchPopover.contentSize.width + 14;
    NSRectEdge edge = right < requiredWidth && left > right ? NSRectEdgeMinX : NSRectEdgeMaxX;
    [_switchPopover showRelativeToRect:rect ofView:anchor preferredEdge:edge];
}

- (void)switchListScrolled:(NSNotification *)note {
    if (_scroll.window && note.object == _scroll.contentView) [self positionSwitchPopover];
}

- (void)requestSwitch:(NSButton *)sender {
    NSString *target = [sender.identifier substringFromIndex:[@"activate:" length]];
    BOOL same = [_switchTarget isEqualToString:target];
    [self cancelSwitch:nil];
    if (same) return;
    _switchTarget = [target copy];
    NSString *name = nil;
    for (NSDictionary *account in self.accounts) {
        if ([account[@"name"] isEqualToString:target]) { name = account[@"label"]; break; }
    }
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, 212, 103));
    label(content, [NSString stringWithFormat:@"切换到「%@」？", name], NSMakeRect(10, 8, 192, 21),
          [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSTextField *message = [NSTextField wrappingLabelWithString:@"Codex 将重新连接，桌面窗口会保留。"];
    message.frame = NSMakeRect(12, 33, 188, 33);
    message.font = [NSFont systemFontOfSize:12];
    message.textColor = NSColor.secondaryLabelColor;
    [content addSubview:message];
    NSButton *cancel = button(content, @"取消", NSMakeRect(58, 70, 56, 24), self, @selector(cancelSwitch:));
    NSButton *confirm = button(content, @"确认切换", NSMakeRect(116, 70, 84, 24), self, @selector(confirmSwitch:));
    cancel.controlSize = confirm.controlSize = NSControlSizeSmall;
    confirm.identifier = target;
    _switchPopover = [[NSPopover alloc] init];
    _switchPopover.behavior = NSPopoverBehaviorApplicationDefined;
    _switchPopover.animates = !NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    _switchPopover.contentViewController = [[[NSViewController alloc] init] autorelease];
    _switchPopover.contentViewController.view = content;
    _switchPopover.contentSize = content.frame.size;
    _scroll.contentView.postsBoundsChangedNotifications = YES;
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(switchListScrolled:)
        name:NSViewBoundsDidChangeNotification object:nil];
    [self positionSwitchPopover];
}

- (void)cancelSwitch:(NSButton *)sender {
    [NSNotificationCenter.defaultCenter removeObserver:self name:NSViewBoundsDidChangeNotification object:nil];
    [_switchTarget release];
    _switchTarget = nil;
    [_switchPopover close];
    [_switchPopover release];
    _switchPopover = nil;
}

- (void)confirmSwitch:(NSButton *)sender {
    if (![_switchTarget isEqualToString:sender.identifier]) return;
    NSString *action = [@"activate-confirmed:" stringByAppendingString:_switchTarget];
    [self cancelSwitch:nil];
    quotaMenuAction((char *)action.UTF8String);
}

- (void)performAccountAction:(NSButton *)sender {
    NSString *action = [[sender.identifier copy] autorelease];
    if (![action hasPrefix:@"select:"]) [_popover close];
    quotaMenuAction((char *)action.UTF8String);
}

- (void)more:(NSButton *)sender {
    NSDictionary *account = self.expandedAccount;
    NSMutableArray *entries = [NSMutableArray array];
    for (NSDictionary *entry in account[@"actions"]) {
        NSString *action = entry[@"action"];
        if (!action || [action hasPrefix:@"select:"] || [action hasPrefix:@"activate:"]) continue;
        if ([account[@"auth_required"] boolValue] && [action hasPrefix:@"reauthorize:"]) continue;
        [entries addObject:entry];
    }
    if ([account[@"detail"] count]) {
        if (entries.count) [entries addObject:@{@"separator":@YES}];
        [entries addObjectsFromArray:account[@"detail"]];
    }
    [self showMenu:entries from:sender];
}

- (void)rebuild {
    [_disclosureTimer invalidate];
    _disclosureTimer = nil;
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
    if (_switchTarget) {
        _scroll.contentView.postsBoundsChangedNotifications = YES;
        [self positionSwitchPopover];
    }
}

- (NSView *)attachDetails:(NSDictionary *)account toRow:(QuotaAccountRow *)parent {
    CGFloat width = NSWidth(parent.frame);
    QuotaPanelView *row = panel_view(NSMakeRect(0, parent.collapsedHeight, width, 0));
    row.identifier = @"account-details";
    [parent addSubview:row];
    CGFloat y = 0;
    NSArray *windows = account[@"other"];
    // 没有主周或五小时窗口时，首个其他窗口已显示在圆环中。
    NSUInteger first = !account[@"weekly"] && !account[@"five_hour"] ? 1 : 0;
    for (NSUInteger index = first; index < windows.count; index += 2) {
        BOOL pair = index + 1 < windows.count;
        CGFloat full = width - 32;
        CGFloat meterWidth = pair ? (full - 16) / 2 : full;
        NSView *meters = panel_view(NSMakeRect(0, y, width, 48));
        quota_meter(meters, windows[index], 16, meterWidth);
        if (pair) quota_meter(meters, windows[index + 1], 32 + meterWidth, meterWidth);
        [row addSubview:meters];
        y += 48;
    }
    if ([account[@"auth_required"] boolValue]) {
        for (NSDictionary *entry in account[@"actions"]) {
            if (![entry[@"action"] hasPrefix:@"reauthorize:"]) continue;
            NSButton *control = button(row, @"重新授权…", NSMakeRect(14, y, 94, 24),
                                       self, @selector(performAccountAction:));
            control.identifier = entry[@"action"];
            control.controlSize = NSControlSizeSmall;
            break;
        }
    } else if ([account[@"card_hint"] length]) {
        NSTextField *hint = label(row, account[@"card_hint"], NSMakeRect(18, y + 5, width - 65, 16),
                                  [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        hint.toolTip = account[@"card_tooltip"];
        hint.accessibilityHelp = hint.toolTip;
    }
    NSButton *more = button(row, @"•••", NSMakeRect(width - 44, y, 32, 24), self, @selector(more:));
    more.bordered = NO;
    more.accessibilityLabel = @"账号详情与更多操作";
    more.toolTip = more.accessibilityLabel;
    [row setFrameSize:NSMakeSize(width, y + 26)];
    return row;
}

- (NSView *)makeContent {
    NSDictionary *panel = _model[@"panel"];
    CGFloat panelWidth = PanelWidth;
    CGFloat width = panelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, width, 0));
    CGFloat y = 0;
    for (NSDictionary *account in self.accounts) {
        BOOL dual = account[@"weekly"] && account[@"five_hour"];
        BOOL hasStatus = [account[@"cached"] boolValue] || [account[@"auth_required"] boolValue];
        CGFloat tileY = hasStatus ? 54 : 35;
        CGFloat tileHeight = dual ? TileHeight : 61;
        CGFloat baseHeight = tileY + tileHeight + 6;
        QuotaAccountRow *row = [[[QuotaAccountRow alloc] initWithFrame:NSMakeRect(0, y, width, baseHeight)] autorelease];
        row.collapsedHeight = baseHeight;
        row.identifier = account[@"name"];
        row.fill = NSColor.controlBackgroundColor;
        row.wantsLayer = YES;
        row.layer.cornerRadius = 10;
        row.layer.borderWidth = 0.5;
        row.layer.borderColor = NSColor.separatorColor.CGColor;
        row.cornerRadius = 10;
        BOOL expanded = [_expanded isEqualToString:row.identifier];
        NSString *name = account[@"label"];
        NSMutableArray *meta = [NSMutableArray array];
        BOOL active = [account[@"active"] boolValue];

        if ([account[@"cached"] boolValue]) [meta addObject:@"缓存"];
        if ([account[@"auth_required"] boolValue]) [meta addObject:@"需重新授权"];
        BOOL pinned = [account[@"selected"] boolValue];
        NSString *plan = account[@"plan"];
        CGFloat top = 8;
        CGFloat left = active ? 34 : 14;
        CGFloat tileWidth = dual ? (width - 18) / 2 : width - 12;
        CGFloat right = active ? width - 12 : width - 85;
        CGFloat headingWidth = right - left - 21;
        NSFont *planFont = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
        CGFloat planWidth = plan.length ? MIN(76, ceil([plan sizeWithAttributes:@{NSFontAttributeName:planFont}].width) + 14) : 0;
        NSFont *nameFont = [NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
        CGFloat naturalWidth = ceil([name sizeWithAttributes:@{NSFontAttributeName:nameFont}].width) + 5;
        if (active) {
            NSImageView *check = [NSImageView imageViewWithImage:[NSImage imageWithSystemSymbolName:@"checkmark.circle.fill" accessibilityDescription:@"当前登录"]];
            check.frame = NSMakeRect(12, top + 1, 18, 18);
            check.contentTintColor = NSColor.systemBlueColor;
            [row addSubview:check];
        }
        CGFloat nameWidth = MIN(headingWidth - planWidth - 4, naturalWidth);
        NSTextField *heading = label(row, name, NSMakeRect(left, top, nameWidth, 21), nameFont,
                                      active ? NSColor.systemBlueColor : NSColor.labelColor);
        if (active) heading.toolTip = [name stringByAppendingString:@" · 当前登录"];
        CGFloat nextX = left + nameWidth + 3;
        if (plan.length) {
            QuotaPanelView *badge = panel_view(NSMakeRect(nextX, top + 2, planWidth, 17));
            badge.cornerRadius = 4;
            NSColor *tint = active ? NSColor.systemBlueColor : ([plan isEqualToString:@"PLUS"] ? NSColor.systemGreenColor : NSColor.secondaryLabelColor);
            badge.fill = [tint colorWithAlphaComponent:0.12];
            [row addSubview:badge];
            label(badge, plan, badge.bounds, planFont, tint).alignment = NSTextAlignmentCenter;
            nextX += planWidth + 2;
        }
        NSString *emptyCaption = [account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度";
        NSString *summary = quota_tile(row, account[@"summary"], NSMakeRect(width - tileWidth - 6, tileY, tileWidth, tileHeight), !dual, emptyCaption);
        if (dual) {
            NSString *shortWindow = quota_tile(row, account[@"five_hour"], NSMakeRect(6, tileY, tileWidth, tileHeight), NO, emptyCaption);
            summary = [NSString stringWithFormat:@"%@，%@", summary, shortWindow];
        }
        NSString *subtitle = [meta componentsJoinedByString:@" · "];
        NSButton *hit = button(row, @"", row.bounds, self, @selector(expand:));
        hit.bordered = NO;
        hit.identifier = row.identifier;
        hit.accessibilityLabel = [NSString stringWithFormat:@"%@，%@，%@，%@，%@", name, plan ?: @"", subtitle, summary,
                                  expanded ? @"收起详情" : @"展开详情"];
        if (active) hit.accessibilityLabel = [hit.accessibilityLabel stringByAppendingString:@"，当前登录"];
        for (NSDictionary *entry in account[@"actions"]) {
            NSString *action = entry[@"action"];
            BOOL pin = [action hasPrefix:@"select:"];
            if (!pin && ![action hasPrefix:@"activate:"]) continue;
            NSString *title = pin ? @"置顶" : @"切换登录";
            NSButton *control;
            if (pin) {
                NSImage *icon = [NSImage imageWithSystemSymbolName:@"pin" accessibilityDescription:title];
                control = [NSButton buttonWithImage:icon target:self action:@selector(performAccountAction:)];
                control.frame = NSMakeRect(nextX, top, 19, 20);
                control.bordered = NO;
                control.contentTintColor = NSColor.secondaryLabelColor;
                [row addSubview:control];
            } else {
                control = button(row, [title stringByAppendingString:@" ›"], NSMakeRect(width - 77, 6, 70, 23),
                                 self, @selector(requestSwitch:));
                control.enabled = ![panel[@"account_busy"] boolValue];
                control.bordered = NO;
                control.wantsLayer = YES;
                control.layer.cornerRadius = 5;
                control.layer.borderWidth = 0.7;
                control.layer.borderColor = NSColor.separatorColor.CGColor;
                control.controlSize = NSControlSizeSmall;
                control.font = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
            }
            control.identifier = action;
            control.accessibilityLabel = [NSString stringWithFormat:@"%@ %@", title, name];
            control.toolTip = pin ? @"移到首行并在菜单栏显示此账号的额度" : control.accessibilityLabel;
        }
        if (subtitle.length) {
            NSTextField *status = label(row, subtitle, NSMakeRect(14, 33, width - 28, 16),
                  [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
            if (status.cell.cellSize.width <= NSWidth(status.frame)) status.toolTip = nil;
        }
        if (pinned) {
            NSImage *icon = [NSImage imageWithSystemSymbolName:@"pin.fill" accessibilityDescription:@"已置顶"];
            NSImageView *pin = [NSImageView imageViewWithImage:icon];
            pin.frame = NSMakeRect(nextX + 2, top + 3, 15, 15);
            pin.contentTintColor = NSColor.controlAccentColor;
            [row addSubview:pin positioned:NSWindowBelow relativeTo:hit];
            hit.accessibilityLabel = [hit.accessibilityLabel stringByAppendingString:@"，已置顶"];
        }
        row.layer.masksToBounds = YES;
        if (expanded) {
            NSView *details = [self attachDetails:account toRow:row];
            [row setFrameSize:NSMakeSize(width, baseHeight + NSHeight(details.frame))];
        }
        [document addSubview:row];
        y += NSHeight(row.frame);
        [document addSubview:panel_view(NSMakeRect(0, y, width, 5))];
        y += 5;
    }
    if (!self.accounts.count) {
        label(document, @"暂无监控账号", NSMakeRect(10, 15, width - 20, 20),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    }
    [document setFrameSize:NSMakeSize(width, y)];
    CGFloat displayHeight = MIN(y, AccountsHeightLimit);
    CGFloat footerY = AccountsTop + displayHeight;
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, panelWidth, footerY + 34));
    label(content, @"Codex 额度", NSMakeRect(PanelInset + 3, 10, 160, 21),
          [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", panelWidth - 67,
                                      self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    toolbar_button(content, @"gearshape", @"设置", panelWidth - 39, self, @selector(manage:));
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
    label(content, status, NSMakeRect(PanelInset + 87, footerY + 9, width - 90, 16),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor).alignment = NSTextAlignmentRight;
    NSButton *add = button(content, @"＋ 添加账号", NSMakeRect(PanelInset, footerY + 5, 82, 24),
           self, @selector(addAccount:));
    add.bordered = NO;
    add.contentTintColor = NSColor.systemGreenColor;
    return content;
}

@end
