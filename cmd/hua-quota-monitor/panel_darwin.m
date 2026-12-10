#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 368;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 72;
static const CGFloat AccountsHeightLimit = 253;
static const CGFloat RowHeight = 46;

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

@interface QuotaPageSelector : NSSegmentedControl
@end

@implementation QuotaPageSelector
- (void)drawRect:(NSRect)dirtyRect {
    NSRect track = self.bounds;
    [[NSColor.labelColor colorWithAlphaComponent:0.075] setFill];
    [[NSBezierPath bezierPathWithRoundedRect:track xRadius:9 yRadius:9] fill];
    CGFloat segmentWidth = NSWidth(track) / self.segmentCount;
    BOOL dark = [[self.effectiveAppearance bestMatchFromAppearancesWithNames:
        @[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
    NSMutableParagraphStyle *style = [[[NSMutableParagraphStyle alloc] init] autorelease];
    style.alignment = NSTextAlignmentCenter;
    for (NSInteger index = 0; index < self.segmentCount; index++) {
        NSRect segment = NSMakeRect(NSMinX(track) + segmentWidth * index, NSMinY(track),
                                   segmentWidth, NSHeight(track));
        BOOL selected = self.selectedSegment == index;
        if (selected) {
            [(dark ? [NSColor colorWithWhite:1 alpha:0.13] : NSColor.whiteColor) setFill];
            [[NSBezierPath bezierPathWithRoundedRect:NSInsetRect(segment, 2, 2)
                                            xRadius:7 yRadius:7] fill];
        }
        NSFont *font = [NSFont systemFontOfSize:11 weight:selected ? NSFontWeightSemibold : NSFontWeightMedium];
        CGFloat height = ceil(font.ascender - font.descender);
        NSRect title = NSMakeRect(NSMinX(segment), NSMidY(segment) - height / 2, segmentWidth, height + 2);
        [[self labelForSegment:index] drawInRect:title withAttributes:@{
            NSFontAttributeName:font, NSParagraphStyleAttributeName:style,
            NSForegroundColorAttributeName:selected ? NSColor.labelColor : NSColor.secondaryLabelColor,
        }];
    }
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

static void quota_meter(NSView *row, NSDictionary *window, CGFloat x, CGFloat width) {
    NSString *value = window[@"remaining"] ?: @"暂无";
    NSString *reset = window[@"reset"];
    NSString *name = window[@"label"];
    if ([name isEqualToString:@"周额度"]) name = @"本周";
    if ([name isEqualToString:@"月额度"]) name = @"本月";
    label(row, name, NSMakeRect(x, 8, width - 29, 15),
          [NSFont systemFontOfSize:9 weight:NSFontWeightMedium], NSColor.secondaryLabelColor).toolTip = window[@"label"];
    NSTextField *remaining = label(row, value, NSMakeRect(x + width - 34, 6, 34, 18),
                                  [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightSemibold],
                                  NSColor.labelColor);
    remaining.alignment = NSTextAlignmentRight;
    remaining.accessibilityLabel = [NSString stringWithFormat:@"%@剩余 %@", window[@"label"], value];

    QuotaPanelView *track = panel_view(NSMakeRect(x, 25, width, 3));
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
        NSTextField *time = label(row, reset, NSMakeRect(x, 33, width, 12),
                                  [NSFont monospacedDigitSystemFontOfSize:9 weight:NSFontWeightRegular],
                                  NSColor.secondaryLabelColor);
        time.toolTip = [reset stringByAppendingString:@" 重置"];
    }
}

static void account_metadata(NSView *row, NSDictionary *account, BOOL active, CGFloat left, CGFloat width) {
    NSFont *font = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
    NSString *plan = account[@"plan"];
    NSString *badge = active ? @"当前登录" : ([account[@"selected"] boolValue] ? @"顶栏" : @"");
    CGFloat offset = left;
    if (plan.length) {
        CGFloat width = ceil([plan sizeWithAttributes:@{NSFontAttributeName:font}].width);
        width = MIN(width + 8, badge.length ? 41 : 96);
        label(row, plan, NSMakeRect(offset, 31, width, 13), font, NSColor.secondaryLabelColor);
        offset += width + 5;
    }
    if (badge.length) {
        CGFloat tagWidth = ceil([badge sizeWithAttributes:@{NSFontAttributeName:font}].width) + 9;
        QuotaPanelView *capsule = panel_view(NSMakeRect(offset, 30, tagWidth, 15));
        capsule.fill = active ? [NSColor.controlAccentColor colorWithAlphaComponent:0.16]
                              : [NSColor.labelColor colorWithAlphaComponent:0.07];
        capsule.cornerRadius = 5;
        [row addSubview:capsule];
        NSTextField *tag = label(capsule, badge, NSMakeRect(0, 1, tagWidth, 13),
                                 font, NSColor.labelColor);
        tag.alignment = NSTextAlignmentCenter;
    } else if ([account[@"cached"] boolValue]) {
        label(row, @"缓存", NSMakeRect(offset, 31, MAX(1, left + width - offset), 13),
              font, NSColor.secondaryLabelColor);
    }
    if ([account[@"cached"] boolValue]) {
        row.toolTip = @"显示上次成功查询的额度";
    }
}

static void account_avatar(NSView *row, NSString *name, BOOL active) {
    QuotaPanelView *avatar = panel_view(NSMakeRect(8, 10, 26, 26));
    NSColor *tint = active ? NSColor.controlAccentColor : NSColor.labelColor;
    avatar.fill = [tint colorWithAlphaComponent:active ? 0.15 : 0.08];
    avatar.cornerRadius = 8;
    avatar.accessibilityElement = NO;
    [row addSubview:avatar];
    NSString *initial = name.length ? [name substringWithRange:[name rangeOfComposedCharacterSequenceAtIndex:0]] : @"?";
    NSTextField *text = label(avatar, [initial uppercaseString], NSMakeRect(0, 4, 26, 17),
                              [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
                              NSColor.labelColor);
    text.alignment = NSTextAlignmentCenter;
    text.accessibilityElement = NO;
}

@interface QuotaPanelController () <NSPopoverDelegate> {
    NSStatusBarButton *_button;
    NSPopover *_popover;
    NSDictionary *_model;
    NSString *_expanded;
    NSScrollView *_scroll;
    id _localMonitor;
    id _globalMonitor;
    BOOL _trackingMenu;
    NSInteger _page;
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
    _popover.delegate = nil;
    [_popover close];
    [_popover release];
    [_model release];
    [_expanded release];
    [super dealloc];
}

- (void)updateModel:(NSDictionary *)model {
    if (_model != model) {
        [_model release];
        _model = [model retain];
    }
    if (_popover.shown) [self rebuild];
}

- (void)showMenu:(NSArray *)entries from:(NSView *)sender {
    NSMenu *menu = quota_menu_for_entries(entries);
    _trackingMenu = YES;
    [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, 0) inView:sender];
    _trackingMenu = NO;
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
    if (_popover.shown) [_popover close];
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
    _page = 0;
    _scroll = nil;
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
        _popover.behavior = NSPopoverBehaviorTransient;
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

- (void)manage:(NSButton *)sender {
    [self showMenu:_model[@"panel"][@"management"] from:sender];
}

- (void)addAccount:(NSButton *)sender {
    NSSet *actions = [NSSet setWithArray:@[
        @"add-current", @"import", @"login", @"temporary-login", @"reopen-login", @"cancel-login",
    ]];
    NSMutableArray *items = [NSMutableArray array];
    for (NSDictionary *entry in _model[@"panel"][@"management"]) {
        NSString *action = entry[@"action"];
        if (action && [actions containsObject:action]) [items addObject:entry];
    }
    [self showMenu:items from:sender];
}

- (void)switchPage:(NSSegmentedControl *)sender {
    if (_page == sender.selectedSegment) return;
    _page = sender.selectedSegment;
    [_expanded release];
    _expanded = nil;
    _scroll = nil;
    [self rebuild];
}

- (void)actions:(NSButton *)sender {
    for (NSDictionary *row in _model[@"panel"][@"accounts"]) {
        if ([row[@"name"] isEqualToString:sender.identifier]) {
            [self showMenu:row[@"actions"] from:sender];
            return;
        }
    }
}

- (void)expand:(NSButton *)sender {
    BOOL close = [_expanded isEqualToString:sender.identifier];
    NSString *name = close ? nil : [sender.identifier copy];
    [_expanded release];
    _expanded = name;
    [self rebuild];
    if (_expanded) {
        for (NSView *row in _scroll.documentView.subviews) {
            if ([row.identifier isEqualToString:_expanded]) {
                [_scroll.documentView scrollRectToVisible:row.frame];
                break;
            }
        }
    }
}

- (void)rebuild {
    CGFloat scrollY = _scroll ? _scroll.contentView.bounds.origin.y : 0;
    NSView *content = [self makeContent];
    NSSize size = content.frame.size;
    _popover.contentViewController.view = content;
    _popover.contentSize = size;
    if (_scroll && scrollY > 0) {
        CGFloat maxY = NSHeight(_scroll.documentView.frame) - NSHeight(_scroll.contentView.bounds);
        [_scroll.contentView scrollToPoint:NSMakePoint(0, MIN(scrollY, MAX(0, maxY)))];
        [_scroll reflectScrolledClipView:_scroll.contentView];
    }
}

- (CGFloat)addDetails:(NSDictionary *)account to:(QuotaPanelView *)row y:(CGFloat)y {
    NSArray *detail = account[@"detail"];
    NSFont *font = [NSFont systemFontOfSize:11];
    y += 4;
    for (NSString *text in detail) {
        const CGFloat width = PanelWidth - 2 * PanelInset - 34;
        NSTextField *field = [NSTextField wrappingLabelWithString:text];
        field.font = font;
        field.textColor = NSColor.secondaryLabelColor;
        CGFloat height = ceil([text boundingRectWithSize:NSMakeSize(width - 2, CGFLOAT_MAX)
                                                  options:NSStringDrawingUsesLineFragmentOrigin
                                               attributes:@{ NSFontAttributeName:font }].size.height);
        field.frame = NSMakeRect(10, y, width, MAX(16, height + 2));
        y += NSHeight(field.frame) + 3;
        [row addSubview:field];
    }
    NSButton *operations = button(row, @"账号操作 ▾", NSMakeRect(6, y + 1, 90, 26),
                                  self, @selector(actions:));
    operations.identifier = account[@"name"];
    return y + 34;
}

- (NSView *)makeContent {
    NSDictionary *panel = _model[@"panel"];
    NSArray *accounts = panel[@"accounts"] ?: @[];
    BOOL showQuota = _page == 0;
    CGFloat width = PanelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, width, 0));
    if (showQuota && accounts.count) {
        document.fill = [NSColor.labelColor colorWithAlphaComponent:0.045];
        document.cornerRadius = 10;
    }
    CGFloat y = 0;
    for (NSDictionary *account in accounts) {
        CGFloat cardWidth = width - 1;
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, cardWidth, RowHeight));
        row.identifier = account[@"name"];
        BOOL active = [account[@"active"] boolValue];
        account_avatar(row, account[@"label"], active);
        BOOL cached = [account[@"cached"] boolValue];
        SEL rowAction = showQuota ? @selector(expand:) : @selector(actions:);
        NSButton *name = button(row, account[@"label"], NSMakeRect(43, 6, showQuota ? 86 : 227, 20),
                                self, rowAction);
        name.bordered = NO;
        name.alignment = NSTextAlignmentLeft;
        name.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        name.lineBreakMode = NSLineBreakByTruncatingTail;
        name.identifier = account[@"name"];
        name.toolTip = account[@"label"];
        if (cached && showQuota) {
            NSImageView *cache = [NSImageView imageViewWithImage:[NSImage
                imageWithSystemSymbolName:@"clock.arrow.circlepath" accessibilityDescription:@"缓存额度"]];
            cache.frame = NSMakeRect(cardWidth - 44, 16, 13, 13);
            cache.contentTintColor = NSColor.secondaryLabelColor;
            cache.toolTip = @"缓存额度";
            [row addSubview:cache];
        }
        account_metadata(row, account, active, 43, 88);

        if (showQuota) {
            NSMutableArray *windows = [NSMutableArray arrayWithCapacity:2];
            if (account[@"five_hour"]) [windows addObject:account[@"five_hour"]];
            if (account[@"weekly"]) [windows addObject:account[@"weekly"]];
            for (NSDictionary *other in account[@"other"]) {
                if (windows.count == 2) break;
                [windows addObject:other];
            }
            const CGFloat metersX = 136;
            const CGFloat gap = 10;
            if (windows.count) {
                CGFloat available = cardWidth - metersX - (cached ? 48 : 30);
                CGFloat meterWidth = (available - gap * (windows.count - 1)) / windows.count;
                for (NSUInteger i = 0; i < windows.count; ++i) {
                    quota_meter(row, windows[i], metersX + i * (meterWidth + gap), meterWidth);
                }
            } else {
                NSString *empty = [account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度窗口";
                label(row, empty, NSMakeRect(metersX, 16, 130, 16),
                      [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
            }
        }

        BOOL expanded = showQuota && [_expanded isEqualToString:account[@"name"]];
        NSButton *disclosure = button(row, expanded ? @"▾" : @"›",
                                      NSMakeRect(cardWidth - 24, 11, 21, 23), self, rowAction);
        disclosure.bordered = NO;
        disclosure.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        disclosure.identifier = account[@"name"];
        disclosure.toolTip = showQuota ? (expanded ? @"收起账号详情" : @"展开账号详情") : @"账号操作";
        disclosure.accessibilityLabel = [NSString stringWithFormat:@"%@：%@", account[@"label"], disclosure.toolTip];
        CGFloat height = expanded ? [self addDetails:account to:row y:RowHeight] : RowHeight;
        [row setFrameSize:NSMakeSize(cardWidth, height)];
        [document addSubview:row];
        y += height;
    }
    if (accounts.count == 0) {
        label(document, @"暂无监控账号，可通过「管理账号」导入。", NSMakeRect(10, 15, width - 20, 22),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    }
    [document setFrameSize:NSMakeSize(width, y)];
    CGFloat displayHeight = MIN(y, AccountsHeightLimit);
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, PanelWidth, AccountsTop + displayHeight + (showQuota ? 24 : 29)));
    label(content, @"Codex 额度", NSMakeRect(PanelInset + 3, 9, 220, 21),
          [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", PanelWidth - 67,
                                      self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    toolbar_button(content, @"gearshape", @"管理账号", PanelWidth - 39, self, @selector(manage:));

    NSSegmentedControl *segments = [[[QuotaPageSelector alloc] initWithFrame:NSMakeRect(PanelInset, 39, width, 24)] autorelease];
    segments.segmentCount = 2;
    segments.trackingMode = NSSegmentSwitchTrackingSelectOne;
    segments.target = self;
    segments.action = @selector(switchPage:);
    [segments setLabel:@"额度" forSegment:0];
    [segments setLabel:@"账号" forSegment:1];
    segments.segmentDistribution = NSSegmentDistributionFillEqually;
    segments.selectedSegment = _page;
    [content addSubview:segments];

    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(PanelInset, AccountsTop, width, displayHeight)] autorelease];
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = y > displayHeight;
    scroll.scrollerStyle = NSScrollerStyleOverlay;
    scroll.autohidesScrollers = YES;
    scroll.documentView = document;
    [content addSubview:scroll];
    _scroll = scroll;

    CGFloat footerY = AccountsTop + displayHeight;
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) {
        status = @"正在刷新…";
    } else if ([panel[@"updated"] length]) {
        status = [@"最近更新 " stringByAppendingString:panel[@"updated"]];
    }
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分查询失败"];
    label(content, status, NSMakeRect(PanelInset + 3, footerY + 5, width - 142, 15),
          [NSFont monospacedDigitSystemFontOfSize:10 weight:NSFontWeightRegular],
          NSColor.secondaryLabelColor);
    if (showQuota) {
        NSString *hint = [panel[@"active"] length] ? @"小字为重置时间" : @"当前登录未匹配";
        NSTextField *legend = label(content, hint, NSMakeRect(PanelWidth - PanelInset - 132, footerY + 5, 129, 15),
              [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
        legend.alignment = NSTextAlignmentRight;
    } else {
        button(content, @"添加账号…", NSMakeRect(PanelWidth - PanelInset - 76, footerY + 2, 76, 23),
               self, @selector(addAccount:));
    }
    return content;
}

@end
