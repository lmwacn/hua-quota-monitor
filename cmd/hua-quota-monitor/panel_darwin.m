#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 412;
static const CGFloat PanelInset = 11;
static const CGFloat TableTop = 76;
static const CGFloat TableHeightLimit = 264;
static const CGFloat RowHeight = 44;

typedef struct { CGFloat x, width; } PanelColumn;
static const PanelColumn AccountColumn = {8, 101};
static const PanelColumn FiveHourColumn = {115, 72};
static const PanelColumn WeeklyColumn = {193, 72};
static const PanelColumn OtherColumn = {271, 87};

@interface QuotaPanelView : NSView
@property(nonatomic, retain) NSColor *fill;
@property(nonatomic) CGFloat cornerRadius;
@end

@implementation QuotaPanelView
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)dirtyRect {
    if (self.fill) {
        [self.fill setFill];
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

static void rule(NSView *parent, CGFloat y, CGFloat x, CGFloat width) {
    NSBox *separator = [[[NSBox alloc] initWithFrame:NSMakeRect(x, y, width, 1)] autorelease];
    separator.boxType = NSBoxSeparator;
    [parent addSubview:separator];
}

static NSColor *window_color(NSDictionary *window) {
    NSString *level = window[@"level"];
    if ([level isEqualToString:@"low"]) return NSColor.systemRedColor;
    if ([level isEqualToString:@"caution"]) return NSColor.systemOrangeColor;
    return window ? NSColor.labelColor : NSColor.secondaryLabelColor;
}

static void window_column(NSView *row, NSDictionary *window, PanelColumn column, BOOL other) {
    NSString *value = window[@"remaining"] ?: @"—";
    NSString *reset = window[@"reset"];
    if (other && window) value = [NSString stringWithFormat:@"%@ %@", window[@"label"], value];
    NSFont *font = other ? [NSFont systemFontOfSize:12 weight:NSFontWeightMedium]
                         : [NSFont monospacedDigitSystemFontOfSize:15 weight:NSFontWeightSemibold];
    label(row, value, NSMakeRect(column.x, reset.length ? 5 : 12, column.width, 20),
          font, window_color(window));
    if (reset.length) {
        label(row, reset, NSMakeRect(column.x, 26, column.width, 13),
              [NSFont monospacedDigitSystemFontOfSize:10 weight:NSFontWeightRegular],
              NSColor.secondaryLabelColor);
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
    CGFloat tableWidth = PanelWidth - PanelInset * 2;
    QuotaPanelView *document = panel_view(NSMakeRect(0, 0, tableWidth, 0));
    CGFloat y = 0;
    for (NSDictionary *account in accounts) {
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, tableWidth - 2, RowHeight));
        row.identifier = account[@"name"];
        BOOL active = [account[@"active"] boolValue];
        BOOL selected = [account[@"selected"] boolValue];
        if (active) {
            row.fill = [NSColor.controlAccentColor colorWithAlphaComponent:0.08];
            row.cornerRadius = 7;
        }
        NSButton *name = button(row, account[@"label"], NSMakeRect(AccountColumn.x, 5, AccountColumn.width, 20),
                                self, @selector(expand:));
        name.bordered = NO;
        name.alignment = NSTextAlignmentLeft;
        name.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        name.lineBreakMode = NSLineBreakByTruncatingTail;
        name.identifier = account[@"name"];
        name.toolTip = account[@"label"];
        NSMutableArray *tags = [NSMutableArray array];
        if ([account[@"plan"] length]) [tags addObject:account[@"plan"]];
        if (active) [tags addObject:@"登录中"];
        if (selected && !active) [tags addObject:@"顶栏"];
        if ([account[@"cached"] boolValue]) [tags addObject:@"缓存"];
        if ([account[@"unavailable"] boolValue]) [tags addObject:@"查询失败"];
        label(row, [tags componentsJoinedByString:@" · "], NSMakeRect(AccountColumn.x, 26, AccountColumn.width, 13),
              [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
        window_column(row, account[@"five_hour"], FiveHourColumn, NO);
        window_column(row, account[@"weekly"], WeeklyColumn, NO);
        window_column(row, [account[@"other"] firstObject], OtherColumn, YES);

        BOOL expanded = [_expanded isEqualToString:account[@"name"]];
        NSButton *disclosure = button(row, expanded ? @"▾" : @"›",
                                      NSMakeRect(tableWidth - 26, 9, 22, 24), self, @selector(expand:));
        disclosure.bordered = NO;
        disclosure.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        disclosure.identifier = account[@"name"];
        disclosure.toolTip = expanded ? @"收起账号详情" : @"展开账号详情";
        disclosure.accessibilityLabel = [NSString stringWithFormat:@"%@：%@", account[@"label"], disclosure.toolTip];
        CGFloat height = expanded ? [self addDetails:account to:row y:RowHeight] : RowHeight;
        [row setFrameSize:NSMakeSize(tableWidth - 2, height)];
        [document addSubview:row];
        y += height;
        if (!active && !expanded) rule(document, y - 1, 10, tableWidth - 20);
    }
    if (accounts.count == 0) {
        label(document, @"暂无监控账号，可通过「管理账号」导入。", NSMakeRect(10, 15, tableWidth - 20, 22),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    }
    [document setFrameSize:NSMakeSize(tableWidth, y)];
    CGFloat displayHeight = MIN(y, TableHeightLimit);
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, PanelWidth, TableTop + displayHeight + 29));
    label(content, @"账号额度", NSMakeRect(PanelInset + 1, 9, 246, 22),
          [NSFont systemFontOfSize:16 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSString *active = panel[@"active"];
    NSString *current = active.length ? [@"当前登录 · " stringByAppendingString:active]
                                     : @"当前登录 · 未匹配账号";
    NSString *selected = panel[@"selected"];
    CGFloat accountWidth = selected.length ? 201 : tableWidth;
    label(content, current, NSMakeRect(PanelInset + 1, 35, accountWidth, 16),
          [NSFont systemFontOfSize:11 weight:NSFontWeightMedium], NSColor.labelColor);
    if (selected.length) {
        NSTextField *top = label(content, [@"顶栏 · " stringByAppendingString:selected],
              NSMakeRect(PanelInset + accountWidth, 35, tableWidth - accountWidth - 1, 16),
              [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        top.alignment = NSTextAlignmentRight;
    }
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", PanelWidth - 67,
                                      self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    toolbar_button(content, @"ellipsis.circle", @"管理账号", PanelWidth - 39, self, @selector(manage:));

    rule(content, 54, PanelInset, tableWidth);
    NSFont *heading = [NSFont systemFontOfSize:11 weight:NSFontWeightMedium];
    label(content, @"账号", NSMakeRect(PanelInset + AccountColumn.x, 60, AccountColumn.width, 14), heading, NSColor.secondaryLabelColor);
    label(content, @"5 小时剩余", NSMakeRect(PanelInset + FiveHourColumn.x, 60, FiveHourColumn.width, 14), heading, NSColor.secondaryLabelColor);
    label(content, @"周剩余", NSMakeRect(PanelInset + WeeklyColumn.x, 60, WeeklyColumn.width, 14), heading, NSColor.secondaryLabelColor);
    label(content, @"其他额度", NSMakeRect(PanelInset + OtherColumn.x, 60, OtherColumn.width, 14), heading, NSColor.secondaryLabelColor);
    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(PanelInset, TableTop, tableWidth, displayHeight)] autorelease];
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = y > displayHeight;
    scroll.scrollerStyle = NSScrollerStyleOverlay;
    scroll.autohidesScrollers = YES;
    scroll.documentView = document;
    [content addSubview:scroll];
    _scroll = scroll;

    CGFloat footerY = TableTop + displayHeight;
    rule(content, footerY + 4, PanelInset, tableWidth);
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) {
        status = @"正在刷新…";
    } else if ([panel[@"updated"] length]) {
        status = [@"最近更新 " stringByAppendingString:panel[@"updated"]];
    }
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分数据暂不可用"];
    label(content, status, NSMakeRect(PanelInset + 2, footerY + 10, tableWidth - 148, 15),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
    NSTextField *legend = label(content, @"小字为重置时间", NSMakeRect(PanelWidth - PanelInset - 137, footerY + 10, 135, 15),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
    legend.alignment = NSTextAlignmentRight;
    return content;
}

@end
