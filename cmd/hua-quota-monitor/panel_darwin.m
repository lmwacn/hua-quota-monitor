#import "panel.h"
#include "_cgo_export.h"
#import <QuartzCore/QuartzCore.h>

static const CGFloat PanelWidth = 325;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 72;
static const CGFloat AccountsHeightLimit = 253;
static const CGFloat RowHeight = 45;
static const CGFloat SideWidth = 258;
static const CGFloat SideGap = 7;

typedef NS_ENUM(NSInteger, QuotaSideKind) {
    QuotaSideNone, QuotaSideAccount, QuotaSideManagement, QuotaSideAdd
};

@interface QuotaSidePanel : NSPanel
@end

@implementation QuotaSidePanel
- (BOOL)canBecomeKeyWindow { return YES; }
@end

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

static NSRect side_frame(NSRect parent, NSRect row, NSRect display, NSSize size) {
    CGFloat x = NSMaxX(parent) + SideGap;
    CGFloat left = NSMinX(parent) - SideGap - size.width;
    if (x + size.width > NSMaxX(display) && left >= NSMinX(display)) x = left;
    x = MAX(NSMinX(display), MIN(x, NSMaxX(display) - size.width));
    CGFloat y = NSMaxY(row) - size.height;
    y = MAX(NSMinY(display), MIN(y, NSMaxY(display) - size.height));
    return NSMakeRect(x, y, size.width, size.height);
}

static NSArray *quota_windows(NSDictionary *account) {
    NSMutableArray *windows = [NSMutableArray array];
    if (account[@"five_hour"]) [windows addObject:account[@"five_hour"]];
    if (account[@"weekly"]) [windows addObject:account[@"weekly"]];
    [windows addObjectsFromArray:account[@"other"] ?: @[]];
    return windows;
}

static NSString *account_summary(NSDictionary *account, BOOL quotaPage) {
    NSMutableArray *fields = [NSMutableArray array];
    if (quotaPage) {
        for (NSDictionary *window in quota_windows(account)) {
            if (fields.count == 2) break;
            NSString *name = window[@"label"];
            if ([name isEqualToString:@"周额度"]) name = @"本周";
            if ([name isEqualToString:@"月额度"]) name = @"本月";
            [fields addObject:[NSString stringWithFormat:@"%@ %@", name, window[@"remaining"]]];
        }
        if (fields.count == 0) {
            [fields addObject:[account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度"];
        }
        if ([account[@"cached"] boolValue]) [fields addObject:@"缓存"];
    } else {
        if ([account[@"plan"] length]) [fields addObject:account[@"plan"]];
        if ([account[@"active"] boolValue]) [fields addObject:@"当前登录"];
        if ([account[@"selected"] boolValue] && ![account[@"active"] boolValue]) [fields addObject:@"顶栏"];
        if (fields.count == 0) [fields addObject:@"已保存"];
    }
    return [fields componentsJoinedByString:@" · "];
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
    NSPanel *_side;
    QuotaSideKind _sideKind;
    NSString *_sideAccount;
    NSButton *_manageButton;
    NSButton *_addButton;
    NSScrollView *_scroll;
    id _localMonitor;
    id _globalMonitor;
    BOOL _trackingMenu;
    BOOL _rebuilding;
    BOOL _sideMore;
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
    [self setScrollView:nil];
    [self hideSide];
    _popover.delegate = nil;
    [_popover close];
    [_popover release];
    [_side release];
    [_model release];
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
        if (event.keyCode == 53 && (event.window == panelWindow || event.window == _side)) {
            [_popover close];
            return nil;
        }
    } else if (event.window != panelWindow && event.window != _button.window && event.window != _side) {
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
    [self hideSide];
    [self setScrollView:nil];
    _page = 0;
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

- (void)manage:(NSButton *)sender {
    [self toggleSide:QuotaSideManagement account:nil];
}

- (void)addAccount:(NSButton *)sender {
    [self toggleSide:QuotaSideAdd account:nil];
}

- (void)switchPage:(NSSegmentedControl *)sender {
    if (_page == sender.selectedSegment) return;
    _page = sender.selectedSegment;
    [self hideSide];
    [self setScrollView:nil];
    [self rebuild];
}

- (void)actions:(NSButton *)sender {
    [self toggleSide:QuotaSideAccount account:sender.identifier];
}

- (void)toggleSide:(QuotaSideKind)kind account:(NSString *)account {
    BOOL close = _sideKind == kind && (kind != QuotaSideAccount || [_sideAccount isEqualToString:account]);
    [self hideSide];
    if (!close) {
        _sideKind = kind;
        _sideAccount = [account copy];
    }
    [self rebuild];
}

- (void)rebuild {
    CGFloat scrollY = _scroll ? _scroll.contentView.bounds.origin.y : 0;
    _rebuilding = YES;
    NSView *content = [self makeContent];
    NSSize size = content.frame.size;
    _popover.contentViewController.view = content;
    _popover.contentSize = size;
    if (_scroll && scrollY > 0) {
        CGFloat maxY = NSHeight(_scroll.documentView.frame) - NSHeight(_scroll.contentView.bounds);
        [_scroll.contentView scrollToPoint:NSMakePoint(0, MIN(scrollY, MAX(0, maxY)))];
        [_scroll reflectScrolledClipView:_scroll.contentView];
    }
    _rebuilding = NO;
    [self refreshSide];
}

- (void)setScrollView:(NSScrollView *)scroll {
    if (_scroll) {
        [NSNotificationCenter.defaultCenter removeObserver:self name:NSViewBoundsDidChangeNotification
                                                     object:_scroll.contentView];
    }
    _scroll = scroll;
    if (scroll) {
        scroll.contentView.postsBoundsChangedNotifications = YES;
        [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(didScroll:)
                                                   name:NSViewBoundsDidChangeNotification object:scroll.contentView];
    }
}

- (NSView *)rowForAccount:(NSString *)account {
    if (!account) return nil;
    for (NSView *row in _scroll.documentView.subviews) {
        if ([row.identifier isEqualToString:account]) return row;
    }
    return nil;
}

- (void)hideSide {
    QuotaPanelView *row = (QuotaPanelView *)[self rowForAccount:_sideAccount];
    row.fill = nil;
    row.needsDisplay = YES;
    if (_side.parentWindow) [_side.parentWindow removeChildWindow:_side];
    [_side orderOut:nil];
    [_sideAccount release];
    _sideAccount = nil;
    _sideKind = QuotaSideNone;
    _sideMore = NO;
}

- (void)performSideAction:(NSButton *)sender {
    NSString *action = [[sender.identifier copy] autorelease];
    [_popover close];
    if (action.length) quotaMenuAction((char *)action.UTF8String);
}

- (void)toggleSideOptions:(NSButton *)sender {
    _sideMore = !_sideMore;
    [self refreshSide];
}

- (NSArray *)sideActionsForAccount:(NSDictionary *)account {
    if (_sideKind == QuotaSideAccount) return account[@"actions"];
    NSArray *management = _model[@"panel"][@"management"];
    if (_sideKind != QuotaSideAdd) return management;
    NSSet *additions = [NSSet setWithArray:@[
        @"add-current", @"import", @"login", @"temporary-login", @"reopen-login", @"cancel-login",
    ]];
    NSMutableArray *items = [NSMutableArray array];
    for (NSDictionary *entry in management) {
        NSString *action = entry[@"action"];
        if (action && [additions containsObject:action]) [items addObject:entry];
    }
    return items;
}

- (NSView *)makeSideContent:(NSDictionary *)account {
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, SideWidth, 0));
    BOOL accountDetails = _sideKind == QuotaSideAccount;
    NSString *title = accountDetails ? account[@"label"] :
                      (_sideKind == QuotaSideAdd ? @"添加账号" : @"菜单栏设置");
    label(content, title, NSMakeRect(14, 11, SideWidth - 28, 23),
          [NSFont systemFontOfSize:16 weight:NSFontWeightSemibold], NSColor.labelColor);
    CGFloat y = 40;
    if (accountDetails) {
        label(content, account_summary(account, NO), NSMakeRect(14, y - 4, SideWidth - 28, 17),
              [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        y += 19;
        NSArray *windows = quota_windows(account);
        CGFloat meterWidth = (SideWidth - 38) / 2;
        for (NSUInteger index = 0; index < windows.count; index += 2) {
            NSView *meters = panel_view(NSMakeRect(0, y, SideWidth, 46));
            quota_meter(meters, windows[index], 14, index + 1 < windows.count ? meterWidth : SideWidth - 28);
            if (index + 1 < windows.count) quota_meter(meters, windows[index + 1], 24 + meterWidth, meterWidth);
            [content addSubview:meters];
            y += 47;
        }
        NSFont *font = [NSFont systemFontOfSize:11];
        for (NSString *text in account[@"detail"]) {
            NSTextField *field = [NSTextField wrappingLabelWithString:text];
            field.font = font;
            field.textColor = NSColor.secondaryLabelColor;
            CGFloat width = SideWidth - 28;
            CGFloat height = ceil([text boundingRectWithSize:NSMakeSize(width - 2, CGFLOAT_MAX)
                                                      options:NSStringDrawingUsesLineFragmentOrigin
                                                   attributes:@{ NSFontAttributeName:font }].size.height);
            field.frame = NSMakeRect(14, y, width, MAX(15, height + 2));
            [content addSubview:field];
            y += NSHeight(field.frame) + 3;
        }
    }
    y += 2;
    QuotaPanelView *separator = panel_view(NSMakeRect(10, y, SideWidth - 20, 1));
    separator.fill = [NSColor.labelColor colorWithAlphaComponent:0.12];
    [content addSubview:separator];
    y += 5;
    BOOL hasMore = NO;
    for (NSDictionary *entry in [self sideActionsForAccount:account]) {
        NSString *action = entry[@"action"];
        if (!action) continue;
        BOOL primary = [action hasPrefix:@"activate:"] || [action hasPrefix:@"select:"] ||
                       [action hasPrefix:@"reauthorize:"];
        if (accountDetails && !primary) {
            hasMore = YES;
            if (!_sideMore) continue;
        }
        NSString *name = entry[@"title"];
        if ([entry[@"checked"] boolValue]) name = [@"✓  " stringByAppendingString:name];
        NSButton *control = button(content, name, NSMakeRect(12, y, SideWidth - 24, 27),
                                   self, @selector(performSideAction:));
        control.identifier = action;
        control.alignment = NSTextAlignmentLeft;
        control.bordered = NO;
        control.font = [NSFont systemFontOfSize:12];
        if ([action hasPrefix:@"delete:"]) {
            control.attributedTitle = [[[NSAttributedString alloc] initWithString:name attributes:@{
                NSForegroundColorAttributeName:NSColor.systemRedColor, NSFontAttributeName:control.font
            }] autorelease];
        }
        y += 27;
    }
    if (hasMore) {
        NSButton *more = button(content, _sideMore ? @"收起其他操作" : @"更多操作…",
                                NSMakeRect(12, y, SideWidth - 24, 25), self, @selector(toggleSideOptions:));
        more.alignment = NSTextAlignmentLeft;
        more.bordered = NO;
        more.font = [NSFont systemFontOfSize:11];
        y += 25;
    }
    [content setFrameSize:NSMakeSize(SideWidth, y + 8)];
    return content;
}

- (NSView *)sideAnchor {
    switch (_sideKind) {
        case QuotaSideAccount: {
            NSView *row = [self rowForAccount:_sideAccount];
            if (!row || !NSIntersectsRect(row.frame, _scroll.documentVisibleRect)) return nil;
            return row;
        }
        case QuotaSideManagement: return _manageButton;
        case QuotaSideAdd: return _addButton;
        case QuotaSideNone: return nil;
    }
}

- (void)placeSide {
    NSView *anchor = [self sideAnchor];
    NSWindow *parent = _popover.contentViewController.view.window;
    if (!anchor.window || !parent) {
        [self hideSide];
        return;
    }
    NSRect row = [anchor.window convertRectToScreen:[anchor convertRect:anchor.bounds toView:nil]];
    NSRect display = (parent.screen ?: NSScreen.mainScreen).visibleFrame;
    [_side setFrame:side_frame(parent.frame, row, display, _side.frame.size) display:YES];
}

- (void)didScroll:(NSNotification *)notification {
    if (!_rebuilding && _side.visible && _sideKind == QuotaSideAccount) [self placeSide];
}

- (void)refreshSide {
    if (_sideKind == QuotaSideNone || !_popover.shown) return;
    NSWindow *parent = _popover.contentViewController.view.window;
    if (![self sideAnchor] || !parent) {
        [self hideSide];
        return;
    }
    NSDictionary *account = nil;
    if (_sideKind == QuotaSideAccount) {
        for (NSDictionary *candidate in _model[@"panel"][@"accounts"]) {
            if ([candidate[@"name"] isEqualToString:_sideAccount]) {
                account = candidate;
                break;
            }
        }
        if (!account) {
            [self hideSide];
            return;
        }
    }
    if (!_side) {
        _side = [[QuotaSidePanel alloc] initWithContentRect:NSMakeRect(0, 0, SideWidth, 1)
            styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
            backing:NSBackingStoreBuffered defer:NO];
        _side.opaque = NO;
        _side.backgroundColor = NSColor.clearColor;
        _side.hasShadow = YES;
        _side.hidesOnDeactivate = NO;
        _side.releasedWhenClosed = NO;
    }
    NSView *content = [self makeSideContent:account];
    CGFloat height = MIN(NSHeight(content.frame), 348);
    NSRect frame = NSMakeRect(0, 0, SideWidth, height);
    NSVisualEffectView *surface = [[[NSVisualEffectView alloc] initWithFrame:frame] autorelease];
    surface.material = NSVisualEffectMaterialPopover;
    surface.blendingMode = NSVisualEffectBlendingModeBehindWindow;
    surface.state = NSVisualEffectStateActive;
    surface.wantsLayer = YES;
    surface.layer.cornerRadius = 12;
    surface.layer.masksToBounds = YES;
    QuotaPanelView *tint = panel_view(frame);
    tint.fill = [NSColor colorWithName:@"QuotaSideSurface" dynamicProvider:^NSColor *(NSAppearance *appearance) {
        NSString *mode = [appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
        return [NSColor colorWithWhite:[mode isEqualToString:NSAppearanceNameDarkAqua] ? 0.16 : 0.975 alpha:0.93];
    }];
    [surface addSubview:tint];
    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:frame] autorelease];
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = NSHeight(content.frame) > height;
    scroll.scrollerStyle = NSScrollerStyleOverlay;
    scroll.autohidesScrollers = YES;
    scroll.documentView = content;
    [surface addSubview:scroll];
    [_side setContentSize:frame.size];
    _side.contentView = surface;
    [self placeSide];
    if (_side.parentWindow != parent) [parent addChildWindow:_side ordered:NSWindowAbove];
    [_side orderFront:nil];
}

- (NSView *)makeContent {
    NSDictionary *panel = _model[@"panel"];
    NSArray *accounts = panel[@"accounts"] ?: @[];
    BOOL showQuota = _page == 0;
    CGFloat width = PanelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, width, 0));
    CGFloat y = 0;
    for (NSDictionary *account in accounts) {
        CGFloat rowWidth = width - 1;
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, rowWidth, RowHeight));
        row.identifier = account[@"name"];
        BOOL active = [account[@"active"] boolValue];
        BOOL selected = _sideKind == QuotaSideAccount && [_sideAccount isEqualToString:row.identifier];
        row.cornerRadius = 8;
        if (selected) row.fill = [NSColor.controlAccentColor colorWithAlphaComponent:0.14];
        account_avatar(row, account[@"label"], active);
        NSString *name = account[@"label"];
        NSFont *nameFont = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        CGFloat nameWidth = active ? MIN(171, ceil([name sizeWithAttributes:@{NSFontAttributeName:nameFont}].width) + 6)
                                   : rowWidth - 71;
        label(row, name, NSMakeRect(44, 6, nameWidth, 19), nameFont, NSColor.labelColor);
        if (active && showQuota) {
            QuotaPanelView *pill = panel_view(NSMakeRect(46 + nameWidth, 8, 47, 15));
            pill.fill = [NSColor.controlAccentColor colorWithAlphaComponent:0.15];
            pill.cornerRadius = 6;
            [row addSubview:pill];
            NSTextField *activeTag = label(pill, @"当前登录", NSMakeRect(0, 1, 47, 13),
                                          [NSFont systemFontOfSize:9 weight:NSFontWeightMedium], NSColor.labelColor);
            activeTag.alignment = NSTextAlignmentCenter;
        }
        NSString *summary = account_summary(account, showQuota);
        label(row, summary, NSMakeRect(44, 26, rowWidth - 70, 15),
              [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        label(row, @"›", NSMakeRect(rowWidth - 20, 12, 14, 20),
              [NSFont systemFontOfSize:16 weight:NSFontWeightMedium], NSColor.secondaryLabelColor);
        NSButton *hit = button(row, @"", row.bounds, self, @selector(actions:));
        hit.bordered = NO;
        hit.identifier = account[@"name"];
        hit.accessibilityLabel = [NSString stringWithFormat:@"%@，%@%@",
            name, active && showQuota ? @"当前登录，" : @"", summary];
        [document addSubview:row];
        y += RowHeight;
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
    _manageButton = toolbar_button(content, @"gearshape", @"管理账号", PanelWidth - 39, self, @selector(manage:));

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
    [self setScrollView:scroll];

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
    _addButton = nil;
    if (showQuota && ![panel[@"active"] length]) {
        NSTextField *hint = label(content, @"当前登录未匹配",
              NSMakeRect(PanelWidth - PanelInset - 132, footerY + 5, 129, 15),
              [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
        hint.alignment = NSTextAlignmentRight;
    } else if (!showQuota) {
        _addButton = button(content, @"添加账号…", NSMakeRect(PanelWidth - PanelInset - 76, footerY + 2, 76, 23),
                            self, @selector(addAccount:));
    }
    return content;
}

@end
