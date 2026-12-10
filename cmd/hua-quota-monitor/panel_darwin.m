#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 576;
static const CGFloat PanelInset = 16;
static const CGFloat TableTop = 117;
static const CGFloat TableHeightLimit = 364;
static const CGFloat RowHeight = 56;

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

static void window_column(NSView *row, NSDictionary *window, CGFloat x, CGFloat width, BOOL other) {
    NSString *value = window[@"remaining"] ?: @"—";
    NSString *reset = window[@"reset"];
    if (other && window) value = [NSString stringWithFormat:@"%@ %@", window[@"label"], value];
    NSFont *font = other ? [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold]
                         : [NSFont monospacedDigitSystemFontOfSize:17 weight:NSFontWeightSemibold];
    label(row, value, NSMakeRect(x, reset.length ? 10 : 17, width, 22), font, window_color(window));
    if (reset.length) {
        label(row, reset, NSMakeRect(x, 33, width, 15),
              [NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightRegular],
              NSColor.secondaryLabelColor);
    }
}

@interface QuotaPanelController () {
    NSStatusBarButton *_button;
    NSPopover *_popover;
    NSDictionary *_model;
    NSString *_expanded;
    NSScrollView *_scroll;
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
    [menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(0, 0) inView:sender];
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
        _popover.contentViewController = [[[NSViewController alloc] init] autorelease];
    }
    [self rebuild];
    [_popover showRelativeToRect:sender.bounds ofView:sender preferredEdge:NSRectEdgeMinY];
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
            row.fill = [NSColor.controlAccentColor colorWithAlphaComponent:0.11];
            row.cornerRadius = 8;
        }
        NSButton *name = button(row, account[@"label"], NSMakeRect(10, 9, 144, 22),
                                self, @selector(expand:));
        name.bordered = NO;
        name.alignment = NSTextAlignmentLeft;
        name.font = [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold];
        name.lineBreakMode = NSLineBreakByTruncatingTail;
        name.identifier = account[@"name"];
        name.toolTip = account[@"label"];
        NSMutableArray *tags = [NSMutableArray array];
        if ([account[@"plan"] length]) [tags addObject:account[@"plan"]];
        if (active) [tags addObject:@"当前登录"];
        if (selected && !active) [tags addObject:@"顶栏主账号"];
        if ([account[@"cached"] boolValue]) [tags addObject:@"缓存"];
        if ([account[@"unavailable"] boolValue]) [tags addObject:@"查询失败"];
        label(row, [tags componentsJoinedByString:@" · "], NSMakeRect(10, 33, 144, 14),
              [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor);
        window_column(row, account[@"five_hour"], 164, 101, NO);
        window_column(row, account[@"weekly"], 279, 101, NO);
        window_column(row, [account[@"other"] firstObject], 393, 109, YES);

        BOOL expanded = [_expanded isEqualToString:account[@"name"]];
        NSButton *disclosure = button(row, expanded ? @"▾" : @"›",
                                      NSMakeRect(tableWidth - 32, 13, 28, 28), self, @selector(expand:));
        disclosure.bordered = NO;
        disclosure.font = [NSFont systemFontOfSize:16 weight:NSFontWeightSemibold];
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
        y = 56;
    }
    [document setFrameSize:NSMakeSize(tableWidth, y)];
    CGFloat displayHeight = MIN(y, TableHeightLimit);
    QuotaPanelView *content = panel_view(NSMakeRect(0, 0, PanelWidth, TableTop + displayHeight + 43));
    label(content, @"Codex 账号额度", NSMakeRect(PanelInset, 15, 337, 25),
          [NSFont systemFontOfSize:19 weight:NSFontWeightSemibold], NSColor.labelColor);
    NSString *active = panel[@"active"];
    NSString *current = active.length ? [@"ChatGPT 当前登录：" stringByAppendingString:active]
                                     : @"ChatGPT 当前登录：未匹配监控账号";
    label(content, current, NSMakeRect(PanelInset, 46, PanelWidth - 2 * PanelInset, 19),
          [NSFont systemFontOfSize:13 weight:NSFontWeightMedium], NSColor.labelColor);
    NSString *selected = panel[@"selected"];
    if (selected.length) {
        label(content, [@"顶栏主账号：" stringByAppendingString:selected],
              NSMakeRect(PanelInset, 67, PanelWidth - 2 * PanelInset, 16), [NSFont systemFontOfSize:11],
              NSColor.secondaryLabelColor);
    }
    NSButton *reload = button(content, @"刷新", NSMakeRect(397, 16, 66, 27), self, @selector(refresh:));
    reload.enabled = ![panel[@"updating"] boolValue];
    button(content, @"管理账号 ▾", NSMakeRect(465, 16, 95, 27), self, @selector(manage:));

    rule(content, 88, PanelInset, tableWidth);
    NSFont *heading = [NSFont systemFontOfSize:11 weight:NSFontWeightMedium];
    label(content, @"账号", NSMakeRect(PanelInset + 10, 98, 144, 15), heading, NSColor.secondaryLabelColor);
    label(content, @"5 小时剩余", NSMakeRect(PanelInset + 164, 98, 101, 15), heading, NSColor.secondaryLabelColor);
    label(content, @"周剩余", NSMakeRect(PanelInset + 279, 98, 101, 15), heading, NSColor.secondaryLabelColor);
    label(content, @"其他额度", NSMakeRect(PanelInset + 393, 98, 109, 15), heading, NSColor.secondaryLabelColor);
    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(PanelInset, TableTop, tableWidth, displayHeight)] autorelease];
    scroll.drawsBackground = NO;
    scroll.hasVerticalScroller = y > displayHeight;
    scroll.scrollerStyle = NSScrollerStyleOverlay;
    scroll.autohidesScrollers = YES;
    scroll.documentView = document;
    [content addSubview:scroll];
    _scroll = scroll;

    CGFloat footerY = TableTop + displayHeight;
    rule(content, footerY + 8, PanelInset, tableWidth);
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) {
        status = @"正在刷新…";
    } else if ([panel[@"updated"] length]) {
        status = [@"最近更新 " stringByAppendingString:panel[@"updated"]];
    }
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分数据暂不可用"];
    label(content, status, NSMakeRect(PanelInset + 2, footerY + 17, tableWidth - 162, 17),
          [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
    NSTextField *legend = label(content, @"— 未返回该额度", NSMakeRect(PanelWidth - PanelInset - 150, footerY + 17, 148, 17),
          [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
    legend.alignment = NSTextAlignmentRight;
    return content;
}

@end
