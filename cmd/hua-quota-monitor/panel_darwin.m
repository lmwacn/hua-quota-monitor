#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 390;
static const CGFloat PanelInset = 10;
static const CGFloat AccountsTop = 39;
static const CGFloat AccountsHeightLimit = 268;
static const CGFloat RowHeight = 51;
static const CGFloat RowGap = 5;

@interface QuotaPanelView : NSView
@property(nonatomic, retain) NSColor *fill;
@property(nonatomic, retain) NSColor *stroke;
@property(nonatomic) CGFloat cornerRadius;
@end

@implementation QuotaPanelView
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)dirtyRect {
    NSRect bounds = self.stroke ? NSInsetRect(self.bounds, 0.5, 0.5) : self.bounds;
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:bounds
                                                         xRadius:self.cornerRadius yRadius:self.cornerRadius];
    if (_fill) {
        [_fill setFill];
        [shape fill];
    }
    if (_stroke) {
        [_stroke setStroke];
        shape.lineWidth = 1;
        [shape stroke];
    }
}
- (void)dealloc {
    [_fill release];
    [_stroke release];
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

static void account_metadata(NSView *row, NSDictionary *account, BOOL active) {
    NSFont *font = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
    NSString *plan = account[@"plan"];
    NSString *badge = active ? @"当前登录" : ([account[@"selected"] boolValue] ? @"顶栏" : @"");
    const CGFloat left = 10;
    CGFloat offset = left;
    if (plan.length) {
        CGFloat width = ceil([plan sizeWithAttributes:@{NSFontAttributeName:font}].width);
        width = MIN(width + 8, badge.length ? 51 : 96);
        label(row, plan, NSMakeRect(offset, 31, width, 13), font, NSColor.secondaryLabelColor);
        offset += width + 5;
    }
    if (badge.length) {
        CGFloat width = ceil([badge sizeWithAttributes:@{NSFontAttributeName:font}].width) + 9;
        QuotaPanelView *capsule = panel_view(NSMakeRect(offset, 30, width, 15));
        capsule.fill = active ? [NSColor.controlAccentColor colorWithAlphaComponent:0.16]
                              : [NSColor.labelColor colorWithAlphaComponent:0.07];
        capsule.cornerRadius = 5;
        [row addSubview:capsule];
        NSTextField *tag = label(capsule, badge, NSMakeRect(0, 1, width, 13),
                                 font, NSColor.labelColor);
        tag.alignment = NSTextAlignmentCenter;
    } else if ([account[@"cached"] boolValue]) {
        label(row, @"缓存", NSMakeRect(offset, 31, MAX(1, 108 - offset), 13),
              font, NSColor.secondaryLabelColor);
    }
    if ([account[@"cached"] boolValue]) {
        row.toolTip = @"显示上次成功查询的额度";
    }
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
    _popover.contentViewController.view = content;
    _popover.contentSize = content.frame.size;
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
    CGFloat width = PanelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, width, 0));
    CGFloat y = 0;
    for (NSDictionary *account in accounts) {
        CGFloat cardWidth = width - 1;
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, cardWidth, RowHeight));
        row.identifier = account[@"name"];
        BOOL active = [account[@"active"] boolValue];
        NSColor *tint = active ? NSColor.controlAccentColor : NSColor.labelColor;
        row.fill = [tint colorWithAlphaComponent:active ? 0.075 : 0.03];
        row.stroke = [tint colorWithAlphaComponent:active ? 0.23 : 0.08];
        row.cornerRadius = 9;
        BOOL cached = [account[@"cached"] boolValue];
        NSButton *name = button(row, account[@"label"], NSMakeRect(10, 7, cached ? 79 : 101, 20),
                                self, @selector(expand:));
        name.bordered = NO;
        name.alignment = NSTextAlignmentLeft;
        name.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        name.lineBreakMode = NSLineBreakByTruncatingTail;
        name.identifier = account[@"name"];
        name.toolTip = account[@"label"];
        if (cached) {
            NSImageView *cache = [NSImageView imageViewWithImage:[NSImage
                imageWithSystemSymbolName:@"clock.arrow.circlepath" accessibilityDescription:@"缓存额度"]];
            cache.frame = NSMakeRect(92, 11, 13, 13);
            cache.contentTintColor = NSColor.secondaryLabelColor;
            cache.toolTip = @"缓存额度";
            [row addSubview:cache];
        }
        account_metadata(row, account, active);

        NSMutableArray *windows = [NSMutableArray arrayWithCapacity:3];
        if (account[@"five_hour"]) [windows addObject:account[@"five_hour"]];
        if (account[@"weekly"]) [windows addObject:account[@"weekly"]];
        for (NSDictionary *other in account[@"other"]) {
            if (windows.count == 3) break;
            [windows addObject:other];
        }
        const CGFloat metersX = 112;
        const CGFloat gap = 9;
        if (windows.count) {
            CGFloat available = cardWidth - metersX - 26;
            CGFloat meterWidth = (available - gap * (windows.count - 1)) / windows.count;
            for (NSUInteger i = 0; i < windows.count; ++i) {
                quota_meter(row, windows[i], metersX + i * (meterWidth + gap), meterWidth);
            }
        } else {
            NSString *empty = [account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度窗口";
            label(row, empty, NSMakeRect(metersX, 17, 130, 16),
                  [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        }

        BOOL expanded = [_expanded isEqualToString:account[@"name"]];
        NSButton *disclosure = button(row, expanded ? @"▾" : @"›",
                                      NSMakeRect(cardWidth - 25, 12, 22, 24), self, @selector(expand:));
        disclosure.bordered = NO;
        disclosure.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        disclosure.identifier = account[@"name"];
        disclosure.toolTip = expanded ? @"收起账号详情" : @"展开账号详情";
        disclosure.accessibilityLabel = [NSString stringWithFormat:@"%@：%@", account[@"label"], disclosure.toolTip];
        CGFloat height = expanded ? [self addDetails:account to:row y:RowHeight] : RowHeight;
        [row setFrameSize:NSMakeSize(cardWidth, height)];
        [document addSubview:row];
        y += height + RowGap;
    }
    if (accounts.count == 0) {
        label(document, @"暂无监控账号，可通过「管理账号」导入。", NSMakeRect(10, 15, width - 20, 22),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    } else {
        y -= RowGap;
    }
    [document setFrameSize:NSMakeSize(width, y)];
    CGFloat displayHeight = MIN(y, AccountsHeightLimit);
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, PanelWidth, AccountsTop + displayHeight + 24));
    label(content, @"Codex 剩余额度", NSMakeRect(PanelInset + 3, 9, 220, 21),
          [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", PanelWidth - 67,
                                      self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    toolbar_button(content, @"ellipsis.circle", @"管理账号", PanelWidth - 39, self, @selector(manage:));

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
    NSString *hint = [panel[@"active"] length] ? @"小字为重置时间" : @"当前登录未匹配监控账号";
    NSTextField *legend = label(content, hint, NSMakeRect(PanelWidth - PanelInset - 132, footerY + 5, 129, 15),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
    legend.alignment = NSTextAlignmentRight;
    return content;
}

@end
