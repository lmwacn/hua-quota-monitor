#import <QuartzCore/QuartzCore.h>
#import "panel.h"
#include "_cgo_export.h"

// 菜单栏应用没有标准“编辑”菜单，交给正在编辑此字段的系统文本编辑器处理。
static BOOL editShortcut(NSTextField *field, NSEvent *event) {
    NSText *editor = field.currentEditor;
    NSEventModifierFlags flags = event.modifierFlags & (NSEventModifierFlagCommand |
        NSEventModifierFlagShift | NSEventModifierFlagOption | NSEventModifierFlagControl);
    if (editor && editor == field.window.firstResponder && event.type == NSEventTypeKeyDown &&
        flags == NSEventModifierFlagCommand) {
        NSString *key = event.charactersIgnoringModifiers.lowercaseString;
        if ([key isEqualToString:@"a"]) { [editor selectAll:field]; return YES; }
        if ([key isEqualToString:@"c"]) { [editor copy:field]; return YES; }
        if (field.editable && [key isEqualToString:@"x"]) { [editor cut:field]; return YES; }
        if (field.editable && [key isEqualToString:@"v"]) { [editor paste:field]; return YES; }
    }
    return NO;
}

@implementation TideTextField
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    return editShortcut(self, event) || [super performKeyEquivalent:event];
}
@end

@interface TideSearchField : NSSearchField
@end

@implementation TideSearchField
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    return editShortcut(self, event) || [super performKeyEquivalent:event];
}
@end

static const CGFloat PanelWidth = 360;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 76;
static const CGFloat AccountsHeightLimit = 416;
static const CGFloat RowHeight = 96;
static const CGFloat TileHeight = 46;


static const NSTimeInterval PageTransitionDuration = 0.18;

static NSString *takeover_status(NSDictionary *connection, NSString *inactive) {
    if ([connection[@"problem"] length]) return @"接管异常";
    if ([connection[@"reload_state"] length]) return connection[@"reload_state"];
    if (![connection[@"managed"] boolValue]) return inactive;
    if ([connection[@"failure"] length]) return @"转发异常";
    return [connection[@"verified"] boolValue] ? @"已接管" : @"已配置";
}

static NSColor *takeover_tint(NSString *state) {
    if ([state hasSuffix:@"失败"] || [state hasSuffix:@"异常"]) return NSColor.systemRedColor;
    if ([state isEqual:@"等待空闲"]) return NSColor.systemOrangeColor;
    if ([state isEqual:@"已接管"] || [state isEqual:@"网关运行中"]) return [NSColor colorWithRed:0.04 green:0.48 blue:0.27 alpha:1];
    if ([state isEqual:@"未接管"] || [state isEqual:@"网关已关闭"] || [state isEqual:@"处理中…"]) return NSColor.secondaryLabelColor;
    return NSColor.systemBlueColor;
}

static CGFloat slide_position(CGFloat from, CGFloat to, NSTimeInterval start) {
    if (start <= 0) return to;
    CGFloat t = MIN(1, MAX(0, (NSProcessInfo.processInfo.systemUptime - start) / PageTransitionDuration));
    return from + (to - from) * t * t * (3 - 2 * t);
}

@interface TidePageTabs : NSSegmentedControl
@property(nonatomic) CGFloat slideFrom;
@property(nonatomic) NSTimeInterval slideStart;
@end

@implementation TidePageTabs
- (void)drawRect:(NSRect)dirtyRect {
    NSRect track = self.bounds;
    BOOL contrast = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast;
    [[NSColor colorWithWhite:contrast ? 0.84 : 0.92 alpha:1] setFill];
    [[NSBezierPath bezierPathWithRoundedRect:track xRadius:10 yRadius:10] fill];
    CGFloat width = NSWidth(track) / self.segmentCount;
    BOOL rtl = self.userInterfaceLayoutDirection == NSUserInterfaceLayoutDirectionRightToLeft;
    CGFloat position = slide_position(self.slideFrom, self.selectedSegment, self.slideStart);
    CGFloat origin = (rtl ? self.segmentCount - 1 - position : position) * width;
    NSRect tileFrame = NSInsetRect(NSMakeRect(origin, NSMinY(track), width, NSHeight(track)), 2, 2);
    NSBezierPath *tile = [NSBezierPath bezierPathWithRoundedRect:tileFrame xRadius:8 yRadius:8];
    [NSColor.whiteColor setFill];
    [tile fill];
    if (contrast) {
        [NSColor.secondaryLabelColor setStroke];
        [tile stroke];
    }
    for (NSInteger index = 0; index < self.segmentCount; index++) {
        CGFloat x = (rtl ? self.segmentCount - 1 - index : index) * width;
        NSRect segment = NSMakeRect(x, NSMinY(track), width, NSHeight(track));
        BOOL selected = self.selectedSegment == index;
        NSDictionary *attributes = @{
            NSFontAttributeName: [NSFont systemFontOfSize:13 weight:selected ? NSFontWeightSemibold : NSFontWeightRegular],
            NSForegroundColorAttributeName: selected ? NSColor.labelColor : NSColor.secondaryLabelColor
        };
        NSString *title = [self labelForSegment:index];
        NSSize size = [title sizeWithAttributes:attributes];
        [title drawAtPoint:NSMakePoint(round(NSMidX(segment) - size.width / 2),
                                       round(NSMidY(segment) - size.height / 2)) withAttributes:attributes];
    }
}
@end

@interface TideScroller : NSScroller
@end

@implementation TideScroller
+ (BOOL)isCompatibleWithOverlayScrollers { return YES; }

- (void)drawKnob {
    NSRect knob = [self rectForPart:NSScrollerKnob];
    if (NSIsEmptyRect(knob)) return;
    BOOL contrast = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast;
    CGFloat width = contrast ? 4 : 3;
    NSRect mark = NSMakeRect(NSMaxX(knob) - width - 1, NSMinY(knob), width, NSHeight(knob));
    [[NSColor.labelColor colorWithAlphaComponent:contrast ? 0.65 : 0.27] setFill];
    [[NSBezierPath bezierPathWithRoundedRect:mark xRadius:width / 2 yRadius:width / 2] fill];
}

- (void)drawRect:(NSRect)dirtyRect { [self drawKnob]; }
@end

static NSScrollView *panel_scroll(NSView *document, CGFloat height) {
    // 仅将滚动区域延伸到右边距，卡片宽度和滑块的原生拖动区域保持独立。
    CGFloat width = NSWidth(document.frame) + PanelInset - 2;
    NSScrollView *scroll = [[[NSScrollView alloc] initWithFrame:NSMakeRect(PanelInset, AccountsTop, width, height)] autorelease];
    scroll.drawsBackground = NO;
    scroll.scrollerStyle = NSScrollerStyleOverlay;
    scroll.verticalScroller = [[[TideScroller alloc] initWithFrame:NSMakeRect(0, 0, 12, height)] autorelease];
    scroll.hasVerticalScroller = NSHeight(document.frame) > height;
    scroll.autohidesScrollers = YES;
    scroll.documentView = document;
    return scroll;
}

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

static QuotaPanelView *popover_surface(NSRect frame) {
    QuotaPanelView *view = panel_view(frame);
    view.fill = NSColor.whiteColor;
    view.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    return view;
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

static NSImage *account_symbol(NSString *kind, BOOL selected) {
    NSImage *image = [NSImage imageWithSize:NSMakeSize(16,16) flipped:NO drawingHandler:^BOOL(NSRect bounds) {
        [NSColor.blackColor set];
        if ([kind isEqual:@"grip"]) {
            for (int x=6; x<=10; x+=4)
                for (int y=4; y<=12; y+=4)
                    [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x-1,y-1,2,2)] fill];
        } else if ([kind isEqual:@"pin"]) {
            NSAffineTransform *transform = [NSAffineTransform transform];
            [transform translateXBy:8 yBy:8];
            [transform rotateByDegrees:-36];
            [transform concat];
            NSImage *pin = [NSImage imageWithSystemSymbolName:selected ? @"pin.fill" : @"pin" accessibilityDescription:nil];
            [pin drawInRect:NSMakeRect(-6,-8,12,16)];
        }
        return YES;
    }];
    image.template = YES;
    return image;
}

static NSString *const AccountDragType = @"app.tide.account-order";

static const CGFloat AccountSpacing = 8;

@interface TideList : QuotaPanelView
@property(nonatomic, assign) QuotaPanelView *placeholder;
@property(nonatomic) BOOL pinned;
@property(nonatomic) BOOL dragging;
@property(nonatomic, copy) NSArray *previewOrder;
@property(nonatomic, assign) QuotaPanelController *controller;
@property(nonatomic) BOOL pendingRefresh;
@property(nonatomic, assign) NSTimer *motion;
- (void)finishDrag:(NSView *)card;
@end

@interface TideGrip : NSImageView <NSDraggingSource>
@end

@implementation TideGrip
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:NSCursor.openHandCursor];
}
- (void)mouseDown:(NSEvent *)event {
    // 等待实际拖动，单击手柄不改变顺序。
}
- (void)mouseDragged:(NSEvent *)event {
    NSView *card = self.superview;
    NSPasteboardItem *data = [[[NSPasteboardItem alloc] init] autorelease];
    [data setString:card.identifier forType:AccountDragType];
    NSDraggingItem *item = [[[NSDraggingItem alloc] initWithPasteboardWriter:data] autorelease];
    NSBitmapImageRep *bitmap = [card bitmapImageRepForCachingDisplayInRect:card.bounds];
    [card cacheDisplayInRect:card.bounds toBitmapImageRep:bitmap];
    NSImage *preview = [[[NSImage alloc] initWithSize:card.bounds.size] autorelease];
    [preview addRepresentation:bitmap];
    [item setDraggingFrame:[self convertRect:card.bounds fromView:card] contents:preview];
    TideList *list = (TideList *)card.superview;
    list.dragging = YES;
    NSDraggingSession *session = [self beginDraggingSessionWithItems:@[item] event:event source:self];
    session.draggingFormation = NSDraggingFormationNone;
}

- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)point operation:(NSDragOperation)operation {
    TideList *list = (TideList *)self.superview.superview;
    [list finishDrag:self.superview];
}
- (NSDragOperation)draggingSession:(NSDraggingSession *)session sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    return context == NSDraggingContextWithinApplication ? NSDragOperationMove : NSDragOperationNone;
}
@end

@interface QuotaPanelController (DragRefresh)
- (void)refreshAfterDrag:(TideList *)list;
@end

@implementation TideList
- (void)dealloc {
    [_previewOrder release];
    [super dealloc];
}

- (NSArray *)orderForGrip:(NSView *)grip atY:(CGFloat)y {
    NSMutableArray *names = [NSMutableArray array];
    NSUInteger index = 0;
    // 按拖动前的行高计算落点，避免动画中的卡片反复触发换位。
    CGFloat top = 0;
    for (NSView *card in self.subviews) {
        if (card == self.placeholder || !card.identifier) continue;
        CGFloat height = NSHeight(card.frame);
        if (card != grip.superview) {
            [names addObject:card.identifier];
            if (y >= top + height / 2) index++;
        }
        top += height + AccountSpacing;
    }
    if (self.pinned) index = MAX(1,index);
    [names insertObject:grip.superview.identifier atIndex:index];
    return names;
}

- (void)preview:(NSArray *)order moving:(NSView *)source {
    if (order == self.previewOrder || [order isEqual:self.previewOrder]) return;
    self.previewOrder = order;
    NSMutableDictionary *cards = [NSMutableDictionary dictionary];
    NSMutableArray *original = [NSMutableArray array];
    for (NSView *card in self.subviews) {
        if (card == self.placeholder || !card.identifier) continue;
        cards[card.identifier] = card;
        [original addObject:card.identifier];
    }
    [self.motion invalidate];
    self.motion = nil;
    NSMutableArray *moves = [NSMutableArray array];
    CGFloat y = 0;
    for (NSString *name in order ?: original) {
        NSView *card = cards[name];
        if (card == source && order) {
            source.alphaValue = 0;
            self.placeholder.frame = NSMakeRect(0,y,NSWidth(card.frame),NSHeight(card.frame));
            self.placeholder.hidden = NO;
        } else if (NSMinY(card.frame) != y) {
            CGFloat from = NSMinY(card.frame), to = y;
            void (^move)(CGFloat) = ^(CGFloat progress) {
                [card setFrameOrigin:NSMakePoint(0, from + (to-from)*progress)];
            };
            [moves addObject:[[move copy] autorelease]];
        }
        y += NSHeight(card.frame) + AccountSpacing;
    }
    if (!order) {
        self.placeholder.hidden = YES;
        source.alphaValue = 1;
    }
    if (!moves.count) return;
    if (NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
        for (void (^move)(CGFloat) in moves) move(1);
        return;
    }
    NSTimeInterval start = NSProcessInfo.processInfo.systemUptime;
    self.motion = [NSTimer timerWithTimeInterval:1.0/60 repeats:YES block:^(NSTimer *timer) {
        CGFloat progress = slide_position(0,1,start);
        for (void (^move)(CGFloat) in moves) move(progress);
        if (progress >= 1) {
            [timer invalidate];
            self.motion = nil;
        }
    }];
    [NSRunLoop.mainRunLoop addTimer:self.motion forMode:NSRunLoopCommonModes];
}

- (void)finishDrag:(NSView *)card {
    [self preview:nil moving:card];
    self.dragging = NO;
    if (self.pendingRefresh) {
        QuotaPanelController *controller = self.controller;
        dispatch_async(dispatch_get_main_queue(), ^{ [controller refreshAfterDrag:self]; });
        self.pendingRefresh = NO;
    }
}

- (NSDragOperation)draggingEntered:(id<NSDraggingInfo>)info {
    return [self draggingUpdated:info];
}
- (NSDragOperation)draggingUpdated:(id<NSDraggingInfo>)info {
    NSView *grip = info.draggingSource;
    if (![grip isKindOfClass:TideGrip.class] || grip.superview.superview != self) return NSDragOperationNone;
    CGFloat y = [self convertPoint:info.draggingLocation fromView:nil].y;
    [self preview:[self orderForGrip:grip atY:y] moving:grip.superview];
    return NSDragOperationMove;
}
- (void)draggingExited:(id<NSDraggingInfo>)info {
    NSView *grip = info.draggingSource;
    if ([grip isKindOfClass:TideGrip.class] && grip.superview.superview == self)
        [self preview:nil moving:grip.superview];
}
- (BOOL)performDragOperation:(id<NSDraggingInfo>)info {
    if ([self draggingUpdated:info] != NSDragOperationMove) return NO;
    NSData *json = [NSJSONSerialization dataWithJSONObject:self.previewOrder options:0 error:nil];
    NSString *value = [[[NSString alloc] initWithData:json encoding:NSUTF8StringEncoding] autorelease];
    if (!value) return NO;
    NSView *grip = info.draggingSource;
    [grip.superview setFrameOrigin:self.placeholder.frame.origin];
    grip.superview.alphaValue = 1;
    self.placeholder.hidden = YES;
    self.previewOrder = nil;
    self.pendingRefresh = YES;
    quotaMenuAction((char *)[@"reorder:" stringByAppendingString:value].UTF8String);
    return YES;
}
@end

static NSString *quota_tile(NSView *parent, NSDictionary *window, NSRect frame, NSString *emptyCaption) {
    NSString *period = window[@"label"];
    if ([period isEqual:@"周额度"]) period = @"本周";
    if ([period isEqual:@"月额度"]) period = @"本月";
    NSString *caption = period.length ? [period stringByAppendingString:@"剩余"] : emptyCaption;
    CGFloat width = NSWidth(frame);
    QuotaPanelView *tile = panel_view(frame);
    [parent addSubview:tile];
    label(tile,caption,NSMakeRect(0,0,width-47,17),[NSFont systemFontOfSize:11 weight:NSFontWeightMedium],NSColor.secondaryLabelColor);
    NSString *value = window[@"remaining"] ?: @"—";
    label(tile,value,NSMakeRect(width-48,-1,48,18),[NSFont monospacedDigitSystemFontOfSize:13 weight:NSFontWeightSemibold],
          [window[@"level"] isEqual:@"low"] ? NSColor.systemRedColor : NSColor.labelColor).alignment = NSTextAlignmentRight;
    QuotaPanelView *track = panel_view(NSMakeRect(1,20,width-2,5));
    track.fill = [NSColor.labelColor colorWithAlphaComponent:0.08];
    track.cornerRadius = 2.5;
    [tile addSubview:track];
    CGFloat amount = NSWidth(track.frame)*[window[@"fraction"] doubleValue];
    if (amount > 0) {
        QuotaPanelView *fill = panel_view(NSMakeRect(0,0,amount,5));
        fill.fill = window_color(window);
        fill.cornerRadius = MIN(2.5,amount/2);
        [track addSubview:fill];
    }
    NSString *reset = window[@"reset_countdown"];
    if (reset.length) {
        NSTextField *time = label(tile,reset,NSMakeRect(0,29,width,16),[NSFont systemFontOfSize:10.5],NSColor.secondaryLabelColor);
        time.toolTip = [window[@"reset"] stringByAppendingString:@" 重置"];
    }
    return [NSString stringWithFormat:@"%@ %@ %@",caption,value,reset ?: @""];
}

@interface QuotaPanelController () <NSPopoverDelegate, NSSearchFieldDelegate> {
    NSStatusBarButton *_button;
    NSPopover *_popover;
    NSDictionary *_model;
    NSScrollView *_scroll;
    id _localMonitor;
    id _globalMonitor;
    BOOL _trackingMenu;
    NSInteger _page;
    NSUInteger _expandedRoute;
    BOOL _allRoutes;
    NSSearchField *_search;
    CGFloat _slideFrom;
    NSTimeInterval _slideStart;
    CGFloat _offsets[3];
    NSString *_switchTarget;
    NSPopover *_switchPopover;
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
    [self cancelSwitch:nil];
    _popover.delegate = nil;
    [_popover close];
    [_popover release];

    _search.delegate = nil;
    [_search release];
    [_model release];
    [super dealloc];
}

- (void)refreshAfterDrag:(TideList *)list {
    if (_popover.shown && _scroll.documentView == list && !list.dragging) [self rebuild];
}

- (void)updateModel:(NSDictionary *)model {
    NSDictionary *old = _model[@"panel"], *next = model[@"panel"];
    BOOL (^changed)(NSString *) = ^BOOL(NSString *key) {
        return old[key] != next[key] && ![old[key] isEqual:next[key]];
    };
    BOOL routesChanged = changed(@"routes") || changed(@"stats") || changed(@"available") ||
        changed(@"participating") || changed(@"weighted") || changed(@"round_robin");
    BOOL quotaChanged = changed(@"weighted") || changed(@"gateway_running") || changed(@"accounts") || changed(@"updated") || changed(@"account_busy") || changed(@"has_error") || changed(@"additions") || changed(@"switch_message");
    BOOL settingsChanged = changed(@"settings") || changed(@"preferences") || changed(@"installing") ||
        changed(@"compression_mode") || changed(@"compression_model");
    BOOL updatingChanged = changed(@"takeover") || changed(@"updating") || changed(@"notice") || changed(@"gateway_running") || changed(@"gateway_error");
    if (_model != model) {
        NSString *oldTop = [self.accounts firstObject][@"name"];
        NSString *newTop = [model[@"panel"][@"accounts"] firstObject][@"name"];
        if (_page == 0 && _scroll && newTop && ![oldTop isEqualToString:newTop]) {
            [_scroll.contentView scrollToPoint:NSZeroPoint];
        }
        [_model release];
        _model = [model retain];
    }
    if (_switchTarget) {
        BOOL available = NO;
        for (NSDictionary *account in self.accounts) {
            if ([account[@"name"] isEqualToString:_switchTarget] && ![account[@"active"] boolValue]
                && ![account[@"auth_required"] boolValue]) available = YES;
        }
        if (!available || [_model[@"panel"][@"account_busy"] boolValue]) {
            [self cancelSwitch:nil];
        }
    }
    TideList *list = (TideList *)_scroll.documentView;
    if ([list isKindOfClass:TideList.class] && list.dragging && (quotaChanged || updatingChanged)) {
        list.pendingRefresh = YES;
        return;
    }
    if (_popover.shown && !_trackingMenu && ((_page == 0 && quotaChanged) || (_page == 1 && routesChanged) || (_page == 2 && settingsChanged) || updatingChanged)) [self rebuild];
}

- (void)showMenu:(NSArray *)entries from:(NSView *)sender belowButton:(BOOL)below {
    NSMenu *menu = quota_menu_for_entries(entries);
    NSPoint location = NSZeroPoint;
    if (below) {
        NSWindow *window = sender.window;
        NSRect button = [window convertRectToScreen:[sender convertRect:sender.bounds toView:nil]];
        NSRect visible = window.screen.visibleFrame;
        CGFloat gap = 8;
        CGFloat height = menu.size.height;
        NSPoint top = NSMakePoint(NSMinX(button), NSMinY(button) - gap);
        if (top.y - height < NSMinY(visible)) {
            if (NSMaxY(button) + gap + height <= NSMaxY(visible)) {
                top.y = NSMaxY(button) + gap + height;
            } else {
                top.x = NSMaxX(button) + gap + menu.size.width <= NSMaxX(visible)
                    ? NSMaxX(button) + gap : NSMinX(button) - gap - menu.size.width;
                top.y = NSMaxY(visible);
            }
        }
        location = [sender convertPoint:[window convertPointFromScreen:top] fromView:nil];
    }
    _trackingMenu = YES;
    [menu popUpMenuPositioningItem:nil atLocation:location inView:sender];
    _trackingMenu = NO;
    if (_popover.shown && !_trackingMenu) [self rebuild];
}

- (NSEvent *)handleLocalEvent:(NSEvent *)event {
    if (!_popover.shown || _trackingMenu) return event;
    NSWindow *panelWindow = _popover.contentViewController.view.window;
    if (event.type == NSEventTypeKeyDown) {
        if (event.keyCode == 53 && _search.currentEditor && _search.stringValue.length) {
            _search.stringValue = @"";
            [self filterAccounts:(TideList *)_scroll.documentView];
            return nil;
        }
        TideList *list = (TideList *)_scroll.documentView;
        if ([list isKindOfClass:TideList.class] && list.dragging) return event;
        if (event.keyCode == 53 && _switchTarget) {
            [self cancelSwitch:nil];
            return nil;
        }
        if (event.keyCode == 53 && event.window == panelWindow) {
            if (_allRoutes) [self toggleHistory:nil];
            else [_popover close];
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
    [self stopOutsideMonitoring];
    _scroll = nil;
    _slideStart = 0;
    _page = 0;
    _search.stringValue = @"";
    _expandedRoute = 0;
    _allRoutes = NO;
    [self cancelSwitch:nil];
}

- (void)toggle:(NSStatusBarButton *)sender {
    if (NSApp.currentEvent.type == NSEventTypeRightMouseUp) {
        [_popover close];
        [self showMenu:_model[@"items"] from:sender belowButton:NO];
        return;
    }
    if (_popover.shown) {
        [_popover close];
        return;
    }
    [self showPanel];
}

- (void)showRoutes {
    _page = 1;
    _allRoutes = YES;
    _slideStart = 0;
    [self showPanel];
}

- (void)showPanel {
    if (!_popover) {
        _popover = [[NSPopover alloc] init];
        _popover.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
        _popover.behavior = NSPopoverBehaviorApplicationDefined;
        _popover.delegate = self;
        _popover.contentViewController = [[[NSViewController alloc] init] autorelease];
    }
    _popover.animates = !NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
    [self rebuild];
    [_popover showRelativeToRect:_button.bounds ofView:_button preferredEdge:NSRectEdgeMinY];
    if (_popover.shown) [self startOutsideMonitoring];
}

- (void)refresh:(NSButton *)sender {
    if (_page == 2) quotaMenuAction("inspect-settings");
    quotaMenuAction("inspect-takeover");
    quotaMenuAction("refresh");
}

- (NSArray *)accounts {
    return _model[@"panel"][@"accounts"] ?: @[];
}

- (void)selectPage:(NSSegmentedControl *)sender {
    [self navigateTo:sender.selectedSegment];
}

- (void)openRouting:(id)sender {
    [self navigateTo:1];
}

- (void)navigateTo:(NSInteger)page {
    if (page == 1 && _allRoutes) {
        [self toggleHistory:nil];
        return;
    }
    if (page < 0 || page > 2 || page == _page) return;
    [self cancelSwitch:nil];
    if (!_allRoutes) _offsets[_page] = _scroll.contentView.bounds.origin.y;
    _allRoutes = NO;
    _expandedRoute = 0;
    _slideFrom = slide_position(_slideFrom, _page, _slideStart);
    _slideStart = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion ? 0 : NSProcessInfo.processInfo.systemUptime;
    _page = page;
    if (page == 2) quotaMenuAction("inspect-settings");
    if (page == 1) quotaMenuAction("inspect-takeover");
    [self rebuildAtOffset:_offsets[page]];
    if (!NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
        _scroll.alphaValue = 0;
        [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
            context.duration = PageTransitionDuration;
            _scroll.animator.alphaValue = 1;
        } completionHandler:nil];
    }
}

- (void)addNavigationTo:(NSView *)content {
    label(content, @"Tide", NSMakeRect(PanelInset + 3, 10, 56, 21),
          [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold], NSColor.labelColor);
    if (_page == 0 && self.accounts.count >= 5) {
        if (!_search) {
            _search = [[TideSearchField alloc] initWithFrame:NSMakeRect(65,8,145,23)];
            _search.placeholderString = @"搜索账号";
            _search.delegate = self;
            _search.accessibilityLabel = @"搜索账号名称或套餐";
        }
        [content addSubview:_search];
    } else if (self.accounts.count < 5) {
        _search.stringValue = @"";
    }
    NSDictionary *panel = _model[@"panel"];
    BOOL running = [panel[@"gateway_running"] boolValue];
    BOOL failed = [panel[@"gateway_error"] length] > 0;
    NSString *state = failed ? @"网关异常" : (running ? @"网关运行中" : @"网关已关闭");
    NSDictionary *connection = panel[@"takeover"];
    if (!failed) state = takeover_status(connection, state);
    NSButton *status = button(content,state,NSMakeRect(PanelWidth-145,7,98,26),self,@selector(openRouting:));
    status.bordered = NO;
    status.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
    status.image = [NSImage imageWithSystemSymbolName:@"circle.fill" accessibilityDescription:nil];
    status.image = [status.image imageWithSymbolConfiguration:[NSImageSymbolConfiguration configurationWithPointSize:8 weight:NSFontWeightRegular]];
    status.imagePosition = NSImageLeading;
    status.imageHugsTitle = YES;
    status.contentTintColor = takeover_tint(state);
    status.toolTip = connection[@"problem"] ?: connection[@"reload_hint"] ?: ([connection[@"verified"] boolValue] ? @"已收到接管配置的成功请求，不代表所有会话都经过 Tide" : @"查看网关与路由");
    TidePageTabs *tabs = [TidePageTabs segmentedControlWithLabels:@[@"账号", @"路由", @"设置"]
        trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(selectPage:)];
    tabs.segmentStyle = NSSegmentStyleRounded;
    CGFloat width = PanelWidth - 2 * PanelInset;
    tabs.frame = NSMakeRect(PanelInset, 37, width, 28);
    tabs.segmentDistribution = NSSegmentDistributionFillEqually;
    tabs.selectedSegment = _page;
    tabs.slideStart = _slideStart;
    tabs.slideFrom = _slideFrom;
    if (_slideStart > 0 && NSProcessInfo.processInfo.systemUptime < _slideStart + PageTransitionDuration) {
        NSTimer *timer = [NSTimer timerWithTimeInterval:1.0 / 60 repeats:YES block:^(NSTimer *tick) {
            tabs.needsDisplay = YES;
            if (!tabs.window || NSProcessInfo.processInfo.systemUptime >= tabs.slideStart + PageTransitionDuration)
                [tick invalidate];
        }];
        [NSRunLoop.mainRunLoop addTimer:timer forMode:NSRunLoopCommonModes];
    }
    tabs.accessibilityLabel = @"Tide 页面";
    [content addSubview:tabs];
    NSButton *reload = toolbar_button(content, @"arrow.clockwise", @"刷新所有账号", PanelWidth - 39,
                                      self, @selector(refresh:));
    reload.enabled = ![_model[@"panel"][@"updating"] boolValue];
}

- (void)addFooterTo:(NSView *)content y:(CGFloat)y {
    if ([_model[@"panel"][@"notice"] length]) {
        label(content,_model[@"panel"][@"notice"],NSMakeRect(PanelInset,y+10,PanelWidth-2*PanelInset,17),
              [NSFont systemFontOfSize:12],NSColor.controlAccentColor).alignment = NSTextAlignmentCenter;
        return;
    }
    NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(0,y,PanelWidth,1)] autorelease];
    line.boxType = NSBoxSeparator;
    [content addSubview:line];
    NSButton *primary = button(content, _page != 0 ? @"额度趋势" : @"添加账号",
        NSMakeRect(PanelInset,y+5,86,25), self, _page != 0 ? @selector(settingAction:) : @selector(addAccount:));
    primary.identifier = _page != 0 ? @"dashboard" : @"add-account";
    primary.image = [NSImage imageWithSystemSymbolName:_page != 0 ? @"chart.xyaxis.line" : @"plus" accessibilityDescription:nil];
    NSButton *quit = button(content, @"退出", NSMakeRect(PanelWidth-PanelInset-56,y+5,56,25), self, @selector(settingAction:));
    quit.identifier = @"quit";
    quit.accessibilityLabel = @"退出 Tide";
    quit.image = [NSImage imageWithSystemSymbolName:@"power" accessibilityDescription:nil];
    for (NSButton *control in @[primary,quit]) {
        control.bordered = NO;
        control.imagePosition = NSImageLeading;
        control.contentTintColor = NSColor.secondaryLabelColor;
        control.font = [NSFont systemFontOfSize:12];
    }
}

- (void)settingAction:(NSButton *)sender {
    NSString *operation = [[sender.identifier copy] autorelease];
    // 勾选结果以落盘后收到的模型为准。
    if ([operation isEqual:@"show-routes"]) { [self navigateTo:1]; return; }
    if ([operation isEqual:@"github"]) {
        [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"https://github.com/lmwacn/codex-tide"]];
        return;
    }
    if ([operation hasPrefix:@"gateway-compression:"] || [operation isEqual:@"takeover-on"] || [operation isEqual:@"takeover-off"] || [operation hasPrefix:@"startup-"] || [operation hasPrefix:@"gateway-account:"] || [@[@"gateway-toggle",@"gateway-mask",@"balance"] containsObject:operation])
        sender.state = sender.state == NSControlStateValueOn ? NSControlStateValueOff : NSControlStateValueOn;
    quotaMenuAction((char *)operation.UTF8String);
}

- (CGFloat)addSettingsGroup:(NSString *)title entries:(NSArray *)entries accessory:(NSPopUpButton *)accessory to:(NSView *)document y:(CGFloat)y {
    NSUInteger count = entries.count + (accessory ? 1 : 0);
    if (!count) return y;
    CGFloat width = NSWidth(document.frame);
    if (title.length) {
        label(document, title, NSMakeRect(7,y,width-14,16), [NSFont systemFontOfSize:11 weight:NSFontWeightSemibold], NSColor.secondaryLabelColor);
        y += 18;
    }
    CGFloat rowHeight = 36;
    QuotaPanelView *card = panel_view(NSMakeRect(0,y,width,count*rowHeight+4));
    card.fill = [NSColor colorWithWhite:0.965 alpha:1];
    card.cornerRadius = 9;
    [document addSubview:card];
    for (NSUInteger i=0; i<count; i++) {
        CGFloat row = 5 + i*rowHeight;
        if (i) {
            NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(38,row-3,width-50,1)] autorelease];
            line.boxType = NSBoxSeparator;
            [card addSubview:line];
        }
        NSDictionary *entry = i < entries.count ? entries[i] : nil;
        NSString *op = entry[@"action"], *name = entry[@"title"];
        NSDictionary *symbols = @{@"startup-on":@"power", @"startup-off":@"power", @"github":@"link", @"release":@"arrow.down.circle", @"gateway-mask":@"lock.shield",
            @"model":@"cpu", @"show-routes":@"desktopcomputer", @"gateway-profile":@"terminal",
            @"balance":@"menubar.rectangle", @"sync":@"arrow.triangle.2.circlepath"};
        NSString *symbol = entry[@"symbol"] ?: symbols[[op hasPrefix:@"check-release:"] ? @"release" : (op ?: @"model")];
        if (symbol && (op || !entry)) {
            NSImageView *icon = [NSImageView imageViewWithImage:[NSImage imageWithSystemSymbolName:symbol accessibilityDescription:nil]];
            icon.frame = NSMakeRect(10,row+5,20,20);
            icon.contentTintColor = NSColor.secondaryLabelColor;
            [card addSubview:icon];
        }
        if (!entry) {
            label(card,@"本地识别模型",NSMakeRect(38,row+6,width-218,18),[NSFont systemFontOfSize:13],NSColor.labelColor);
            [accessory setFrameOrigin:NSMakePoint(width-172,row+2)];
            [card addSubview:accessory];
            continue;
        }
        if ([op hasPrefix:@"startup-"] || [op hasPrefix:@"gateway-compression:"] || [op isEqual:@"gateway-mask"] || [op isEqual:@"balance"]) {
            NSSwitch *control = [[[NSSwitch alloc] initWithFrame:NSMakeRect(width-46,row+4,36,22)] autorelease];
            control.controlSize = NSControlSizeSmall;
            control.state = [entry[@"checked"] boolValue];
            control.enabled = ![entry[@"disabled"] boolValue];
            control.identifier = op;
            control.accessibilityLabel = name;
            control.accessibilityHelp = entry[@"help"];
            control.target = self;
            control.action = @selector(settingAction:);
            label(card,name,NSMakeRect(38,row+6,width-96,18),[NSFont systemFontOfSize:13],control.enabled ? NSColor.labelColor : NSColor.disabledControlTextColor);
            [card addSubview:control];
        } else if (op) {
            BOOL editModel = [op isEqual:@"compression-model"];
            NSButton *control = [NSButton buttonWithTitle:name target:self action:editModel ? @selector(editCompressionModel:) : @selector(settingAction:)];
            control.enabled = ![entry[@"disabled"] boolValue];
            control.bordered = NO;
            control.image = [NSImage imageWithSystemSymbolName:@"chevron.right" accessibilityDescription:nil];
            control.imagePosition = NSImageRight;
            control.frame = NSMakeRect(36,row-3,width-48,rowHeight);
            control.alignment = NSTextAlignmentLeft;
            control.lineBreakMode = NSLineBreakByTruncatingTail;
            control.identifier = op;
            control.toolTip = name;
            if (editModel) {
                control.accessibilityValue = entry[@"state"];
                control.toolTip = entry[@"state"];
            }
            if ([entry[@"state"] length]) {
                label(card,entry[@"state"],NSMakeRect(width-135,row+7,98,16),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor).alignment = NSTextAlignmentRight;
            }
            [card addSubview:control];
        } else {
            label(card,name,NSMakeRect(12,row+6,width-24,18),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor);
        }
    }
    return NSMaxY(card.frame)+10;
}

- (NSView *)makeSettings {
    CGFloat width = PanelWidth-2*PanelInset;
    QuotaPanelView *document = panel_view(NSMakeRect(0,0,width,0));
    NSDictionary *panel = _model[@"panel"], *prefs = panel[@"preferences"];
    NSMutableArray *privacy = [NSMutableArray array], *clients = [NSMutableArray array], *other = [NSMutableArray array];
    for (NSDictionary *entry in panel[@"settings"]) {
        if (entry[@"children"]) {
            for (NSDictionary *child in entry[@"children"]) {
                NSString *op = child[@"action"];
                if ([op isEqual:@"gateway-mask"] || [op hasPrefix:@"privacy-"]) [privacy addObject:child];
                if ([op isEqual:@"gateway-profile"]) {
                    [clients addObject:@{@"title":@"安装独立 CLI 配置", @"action":op,
                        @"state":[prefs[@"cli"] length] ? prefs[@"cli"] : @"检测中…"}];
                }
            }
        } else if (entry[@"action"] && ![@[@"quit",@"dashboard"] containsObject:entry[@"action"]]) [other addObject:entry];
    }
    NSString *startup = prefs[@"startup"];
    if ([startup isEqual:@"已开启"] || [startup isEqual:@"已关闭"]) {
        BOOL on = [startup isEqual:@"已开启"];
        [other addObject:@{@"title":@"登录时启动", @"action":on ? @"startup-off" : @"startup-on", @"checked":@(on)}];
    } else {
        [other addObject:@{@"title":[@"登录时启动 · " stringByAppendingString:startup.length ? startup : @"检测中…"]}];
    }
    CGFloat y = 0;
    NSMutableArray *rules = [NSMutableArray array];
    NSPopUpButton *models = [[[NSPopUpButton alloc] initWithFrame:NSMakeRect(width-172,0,162,26) pullsDown:NO] autorelease];
    [models addItemWithTitle:@"不使用模型"];
    models.lastItem.representedObject = @"privacy-off";
    for (NSDictionary *entry in privacy) {
        if ([entry[@"action"] hasPrefix:@"privacy-"]) {
            [models addItemWithTitle:entry[@"title"]];
            models.lastItem.representedObject = entry[@"action"];
            if ([entry[@"checked"] boolValue]) [models selectItem:models.lastItem];
        } else [rules addObject:entry];
    }
    models.target = self;
    models.action = @selector(selectPrivacyModel:);
    models.accessibilityLabel = @"本地识别模型";
    models.enabled = ![panel[@"installing"] boolValue];
    y = [self addSettingsGroup:@"隐私保护" entries:rules accessory:models to:document y:y];
    if (models.indexOfSelectedItem > 0) {
        NSString *state = models.enabled ? ([prefs[@"model"] length] ? prefs[@"model"] : @"检测中…") : @"正在准备…";
        label(document,[@"模型状态 · " stringByAppendingString:state],NSMakeRect(12,y-4,width-24,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor);
        y += 21;
    }
    [clients insertObject:@{@"title":@"接管 Codex", @"action":@"show-routes",
        @"state":takeover_status(panel[@"takeover"], [prefs[@"desktop"] isEqual:@"配置冲突"] ? @"配置冲突" : @"前往路由")} atIndex:0];
    y = [self addSettingsGroup:@"客户端接入" entries:clients accessory:nil to:document y:y];
    y = [self addCompressionSettingsTo:document y:y];
    y = [self addSettingsGroup:@"通用" entries:other accessory:nil to:document y:y];
    NSString *version = [NSBundle.mainBundle objectForInfoDictionaryKey:@"CFBundleShortVersionString"];
    NSMutableArray *about = [NSMutableArray array];
    if (version.length) {
        [about addObject:@{@"title":@"检查更新",@"action":[@"check-release:" stringByAppendingString:version],@"state":[@"v" stringByAppendingString:version]}];
    }
    [about addObject:@{@"title":@"GitHub",@"action":@"github"}];
    y = [self addSettingsGroup:@"关于 Tide" entries:about accessory:nil to:document y:y];
    return [self pageWithDocument:document height:y];
}

- (void)selectPrivacyModel:(NSPopUpButton *)sender {
    quotaMenuAction((char *)[sender.selectedItem.representedObject UTF8String]);
}

- (void)addWeightFor:(NSDictionary *)account to:(NSView *)parent right:(CGFloat)right y:(CGFloat)y {
    NSInteger weight = [account[@"weight"] integerValue];
    NSTextField *value = label(parent,[account[@"weight"] stringValue],NSMakeRect(right-62,y+4,32,18),
        [NSFont monospacedDigitSystemFontOfSize:12 weight:NSFontWeightMedium],NSColor.labelColor);
    value.alignment = NSTextAlignmentCenter;
    value.accessibilityLabel = [account[@"label"] stringByAppendingString:@"的路由权重"];
    for (NSString *op in @[@"weight-down:",@"weight-up:"]) {
        BOOL up = [op isEqual:@"weight-up:"];
        NSButton *step = button(parent,up ? @"+" : @"−",NSMakeRect(right-(up ? 28 : 92),y,28,24),self,@selector(settingAction:));
        step.identifier = [op stringByAppendingString:account[@"name"]];
        step.accessibilityLabel = [NSString stringWithFormat:@"%@%@权重",account[@"label"],up ? @"增加" : @"降低"];
        step.enabled = up ? weight < 10 : weight > 1;
    }
}

- (void)changeStrategy:(NSSegmentedControl *)sender {
    NSString *action = @[@"automatic", @"weighted", @"round-robin"][sender.selectedSegment];
    sender.selectedSegment = [self strategyIndex];
    quotaMenuAction((char *)action.UTF8String);
}

- (NSInteger)strategyIndex {
    NSDictionary *panel = _model[@"panel"];
    if ([panel[@"round_robin"] boolValue]) return 2;
    return [panel[@"weighted"] boolValue] ? 1 : 0;
}

- (CGFloat)addCompressionSettingsTo:(NSView *)document y:(CGFloat)y {
    NSDictionary *panel = _model[@"panel"];
    NSString *mode = panel[@"compression_mode"];
    BOOL native = [mode isEqual:@"native"], local = [mode isEqual:@"local"];
    BOOL busy = [panel[@"takeover"][@"busy"] boolValue];
    NSString *hint = @"由 Codex 原生压缩，加密摘要可能只能由原账号续接。";
    if (!native) {
        NSString *summary = local ? @"在本机摘录，不调用模型压缩。" : @"自动生成摘要，会消耗模型额度。失败时改用本地摘录。";
        hint = [summary stringByAppendingString:@"续接时摘录可能发给参与账号。"];
    }
    NSMutableArray *entries = [NSMutableArray arrayWithObjects:
        @{@"title":@"原生压缩", @"symbol":@"arrow.down.right.and.arrow.up.left",
          @"action":native ? @"gateway-compression:smart" : @"gateway-compression:native",
          @"checked":@(native), @"disabled":@(busy || local), @"help":hint},
        @{@"title":@"仅本地摘录", @"symbol":@"doc.text",
          @"action":local ? @"gateway-compression:smart" : @"gateway-compression:local",
          @"checked":@(local), @"disabled":@(busy || native), @"help":hint}, nil];
    if (!native && !local) {
        NSString *model = panel[@"compression_model"];
        [entries addObject:@{@"title":@"压缩模型", @"symbol":@"cpu", @"action":@"compression-model",
            @"state":model.length ? model : @"跟随当前模型", @"disabled":@(busy)}];
    }
    y = [self addSettingsGroup:@"高级 · 上下文压缩" entries:entries accessory:nil to:document y:y];
    NSTextField *details = [NSTextField wrappingLabelWithString:hint];
    details.font = [NSFont systemFontOfSize:11];
    details.textColor = NSColor.secondaryLabelColor;
    CGFloat width = NSWidth(document.frame)-24;
    CGFloat height = ceil([details.cell cellSizeForBounds:NSMakeRect(0,0,width,CGFLOAT_MAX)].height)+2;
    details.frame = NSMakeRect(12,y-4,width,height);
    [document addSubview:details];
    return NSMaxY(details.frame)+10;
}

- (void)editCompressionModel:(NSButton *)sender {
    NSAlert *dialog = [[[NSAlert alloc] init] autorelease];
    dialog.messageText = @"压缩模型";
    dialog.informativeText = @"输入模型 ID，仅用于自动生成摘要。留空则跟随当前模型。";
    NSTextField *input = [[[TideTextField alloc] initWithFrame:NSMakeRect(0,0,260,24)] autorelease];
    input.stringValue = _model[@"panel"][@"compression_model"] ?: @"";
    input.accessibilityLabel = @"压缩模型 ID";
    input.placeholderString = @"跟随当前模型";
    dialog.accessoryView = input;
    dialog.window.initialFirstResponder = input;
    [dialog addButtonWithTitle:@"保存"];
    [dialog addButtonWithTitle:@"取消"];
    _trackingMenu = YES;
    NSModalResponse answer = [dialog runModal];
    _trackingMenu = NO;
    if (answer == NSAlertFirstButtonReturn) {
        NSString *model = [input.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
        NSString *action = [@"gateway-compression-model:" stringByAppendingString:model.length ? model : @"follow"];
        quotaMenuAction((char *)action.UTF8String);
    }
    if (_popover.shown) [self rebuild];
}

- (void)copyAddress:(NSButton *)sender {
    NSPasteboard *pasteboard = NSPasteboard.generalPasteboard;
    [pasteboard clearContents];
    sender.title = [pasteboard setString:_model[@"panel"][@"address"] forType:NSPasteboardTypeString] ? @"已复制" : @"复制失败";
}

- (void)toggleRoute:(NSButton *)sender {
    NSUInteger requestID = sender.identifier.integerValue;
    _expandedRoute = _expandedRoute == requestID ? 0 : requestID;
    [self rebuild];
}

- (void)toggleHistory:(NSButton *)sender {
    if (!_allRoutes) _offsets[1] = _scroll.contentView.bounds.origin.y;
    _allRoutes = !_allRoutes;
    _expandedRoute = 0;
    [self rebuildAtOffset:_allRoutes ? 0 : _offsets[1]];
    if (!NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
        _scroll.wantsLayer = YES;
        CATransition *transition = [CATransition animation];
        transition.type = kCATransitionPush;
        transition.subtype = _allRoutes ? kCATransitionFromRight : kCATransitionFromLeft;
        transition.duration = PageTransitionDuration;
        [_scroll.layer addAnimation:transition forKey:@"history"];
    }
}

static void forwardingLine(NSView *parent, NSRect frame, NSColor *color, BOOL active) {
    NSView *wire = [[[NSView alloc] initWithFrame:frame] autorelease];
    wire.wantsLayer = YES;
    [parent addSubview:wire];
    CGFloat end = NSWidth(frame)-9;
    CAShapeLayer *path = [CAShapeLayer layer];
    CGMutablePathRef shape = CGPathCreateMutable();
    CGPathMoveToPoint(shape,NULL,3,9);
    CGPathAddLineToPoint(shape,NULL,end,9);
    path.path = shape;
    CGPathRelease(shape);
    path.strokeColor = color.CGColor;
    path.lineWidth = 1.5;
    path.lineCap = kCALineCapRound;
    [wire.layer addSublayer:path];
    CALayer *dot = [CALayer layer];
    dot.frame = CGRectMake(end-3,6,6,6);
    dot.cornerRadius = 3;
    dot.backgroundColor = color.CGColor;
    [wire.layer addSublayer:dot];
    if (!active || NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) return;
    path.lineDashPattern = @[@3,@5];
    CABasicAnimation *flow = [CABasicAnimation animationWithKeyPath:@"lineDashPhase"];
    flow.fromValue = @0;
    flow.toValue = @(-8);
    flow.duration = 0.7;
    flow.repeatCount = HUGE_VALF;
    [path addAnimation:flow forKey:@"flow"];
    CALayer *halo = [CALayer layer];
    halo.frame = dot.frame;
    halo.cornerRadius = 3;
    halo.backgroundColor = color.CGColor;
    [wire.layer addSublayer:halo];
    CABasicAnimation *pulse = [CABasicAnimation animationWithKeyPath:@"transform.scale"];
    pulse.fromValue = @1;
    pulse.toValue = @2.8;
    CABasicAnimation *fade = [CABasicAnimation animationWithKeyPath:@"opacity"];
    fade.fromValue = @0.4;
    fade.toValue = @0;
    CAAnimationGroup *group = [CAAnimationGroup animation];
    group.animations = @[pulse,fade];
    group.duration = 1.4;
    group.repeatCount = HUGE_VALF;
    [halo addAnimation:group forKey:@"pulse"];
}

- (NSView *)makeRoutes {
    if (_allRoutes) return [self requestHistory];
    CGFloat width = PanelWidth-2*PanelInset;
    QuotaPanelView *document = panel_view(NSMakeRect(0,0,width,0));
    NSDictionary *panel = _model[@"panel"];
    BOOL running = [panel[@"gateway_running"] boolValue];
    QuotaPanelView *gateway = panel_view(NSMakeRect(0,0,width,132));
    gateway.fill = [NSColor colorWithWhite:0.965 alpha:1];
    gateway.cornerRadius = 12;
    [document addSubview:gateway];
    label(gateway,@"本地网关",NSMakeRect(12,10,100,20),[NSFont boldSystemFontOfSize:14],NSColor.labelColor);
    NSSwitch *toggle = [[[NSSwitch alloc] initWithFrame:NSMakeRect(width-52,7,40,24)] autorelease];
    toggle.identifier = @"gateway-toggle";
    toggle.accessibilityLabel = @"本地网关";
    toggle.state = running;
    toggle.target = self;
    toggle.action = @selector(settingAction:);
    [gateway addSubview:toggle];
    label(gateway,panel[@"address"],NSMakeRect(12,35,width-87,17),[NSFont monospacedSystemFontOfSize:11 weight:NSFontWeightRegular],NSColor.secondaryLabelColor);
    NSButton *copy = button(gateway,@"复制",NSMakeRect(width-66,31,57,23),self,@selector(copyAddress:));
    copy.bordered = NO;
    copy.contentTintColor = NSColor.controlAccentColor;
    copy.font = [NSFont systemFontOfSize:12];
    NSSegmentedControl *strategy = [NSSegmentedControl segmentedControlWithLabels:@[@"自动分配",@"按权重",@"轮询"]
        trackingMode:NSSegmentSwitchTrackingSelectOne target:self action:@selector(changeStrategy:)];
    strategy.frame = NSMakeRect(10,61,width-20,29);
    strategy.segmentDistribution = NSSegmentDistributionFillEqually;
    strategy.selectedSegment = [self strategyIndex];
    strategy.accessibilityLabel = @"新会话分配策略";
    [gateway addSubview:strategy];
    NSString *summary = [NSString stringWithFormat:@"参与账号 %ld    可用账号 %ld",(long)[panel[@"participating"] integerValue],(long)[panel[@"available"] integerValue]];
    if (running && ![panel[@"participating"] integerValue]) summary = @"请到「账号」页勾选参与路由的账号";
    if (!running) summary = @"开启网关后可在「账号」页选择参与账号";
    label(gateway,panel[@"gateway_error"] ?: summary,NSMakeRect(12,100,width-24,18),[NSFont systemFontOfSize:12],
        panel[@"gateway_error"] ? NSColor.systemRedColor : NSColor.secondaryLabelColor);

    NSDictionary *connection = panel[@"takeover"];
    BOOL managed = [connection[@"managed"] boolValue], verified = [connection[@"verified"] boolValue];
    BOOL busy = [connection[@"busy"] boolValue], problem = [connection[@"problem"] length] > 0;
    toggle.enabled = !busy;
    QuotaPanelView *client = panel_view(NSMakeRect(0,140,width,62));
    client.fill = gateway.fill;
    client.cornerRadius = 12;
    [document addSubview:client];
    label(client,@"接管 Codex",NSMakeRect(12,8,107,20),[NSFont boldSystemFontOfSize:14],NSColor.labelColor);
    NSSwitch *take = [[[NSSwitch alloc] initWithFrame:NSMakeRect(width-52,7,40,24)] autorelease];
    take.identifier = managed ? @"takeover-off" : @"takeover-on";
    take.accessibilityLabel = @"接管 Codex 桌面端和 CLI 的默认请求";
    take.state = managed;
    take.enabled = !busy && (managed || (running && [panel[@"available"] integerValue]>0));
    take.target = self;
    take.action = @selector(settingAction:);
    [client addSubview:take];
    NSString *result = takeover_status(connection, @"未接管");
    if (busy && !problem && ![connection[@"reload_state"] length]) result = @"处理中…";
    label(client,result,NSMakeRect(121,10,width-182,18),[NSFont systemFontOfSize:12 weight:NSFontWeightMedium],takeover_tint(result)).alignment = NSTextAlignmentRight;
    NSString *hint = !running ? @"先开启本地网关" : ![panel[@"available"] integerValue] ? @"暂无可用账号，请检查参与账号和额度" : managed ? (verified ? @"已收到新会话请求，旧会话可能仍走原线路" : @"在 Codex 发送新消息，确认请求经过 Tide") : @"桌面端与 CLI 共用默认配置，保留当前登录";
    hint = connection[@"problem"] ?: connection[@"reload_hint"] ?: connection[@"failure"] ?: hint;
    BOOL retry = !problem && [connection[@"retry_reload"] boolValue];
    CGFloat hintWidth = width-24-(retry ? 48 : 0);
    NSTextField *note = [NSTextField wrappingLabelWithString:hint];
    note.font = [NSFont systemFontOfSize:11];
    note.textColor = NSColor.secondaryLabelColor;
    CGFloat hintHeight = MAX(18,ceil([note.cell cellSizeForBounds:NSMakeRect(0,0,hintWidth,CGFLOAT_MAX)].height)+2);
    note.frame = NSMakeRect(12,34,hintWidth,hintHeight);
    [client addSubview:note];
    if (retry) {
        NSButton *again = button(client,@"重试",NSMakeRect(width-54,30,44,23),self,@selector(settingAction:));
        again.identifier = @"takeover-retry";
        again.accessibilityLabel = @"重试连接 Codex 后台";
        again.bordered = NO;
        again.enabled = !busy;
        again.contentTintColor = NSColor.controlAccentColor;
        again.font = [NSFont systemFontOfSize:12];
    }
    [client setFrameSize:NSMakeSize(width,NSMaxY(note.frame)+9)];

    CGFloat statsTop = NSMaxY(client.frame)+13;
    NSDictionary *stats = panel[@"stats"];
    NSDictionary *tokens = stats[@"tokens"];
    NSInteger samples = [tokens[@"samples"] integerValue];
    NSArray *values = @[[stats[@"count"] stringValue] ?: @"0",stats[@"success"] ?: @"—",stats[@"average"] ?: @"—",
        samples ? [tokens[@"input"] stringValue] : @"—",samples ? [tokens[@"output"] stringValue] : @"—",tokens[@"speed"] ?: @"—"];
    NSArray *titles = @[@"今日请求",@"HTTP 成功率",@"平均耗时",@"输入 Token",@"输出 Token",@"平均 Token/s"];
    NSString *speedHint = @"估算生成速度，按非推理输出 Token 数除以首末输出片段间隔。仅统计可测速的请求。";
    NSString *totalHint = [NSString stringWithFormat:@"今日有 %ld 次请求返回用量，合计 %lld Token（含推理）",(long)samples,
        [tokens[@"input"] longLongValue]+[tokens[@"output"] longLongValue]];
    CGFloat column = width/3;
    for (NSInteger i=0;i<6;i++) {
        CGFloat left = i%3*column, top = statsTop+i/3*48;
        NSTextField *number = label(document,values[i],NSMakeRect(left,top,column,21),[NSFont monospacedDigitSystemFontOfSize:[values[i] length]>9 ? 12 : 16 weight:NSFontWeightSemibold],NSColor.labelColor);
        number.alignment = NSTextAlignmentCenter;
        NSTextField *caption = label(document,titles[i],NSMakeRect(left,top+23,column,16),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor);
        caption.alignment = NSTextAlignmentCenter;
        if (i>=3) number.toolTip = caption.toolTip = i==5 ? speedHint : totalHint;
    }
    CGFloat y = statsTop+96;
    if ([stats[@"warning"] length]) {
        label(document,stats[@"warning"],NSMakeRect(6,y,width-12,17),[NSFont systemFontOfSize:11],NSColor.systemRedColor);
        y += 21;
    }
    NSArray *rows = panel[@"routes"] ?: @[];
    NSDictionary *current = rows.firstObject;
    NSUInteger active = 0;
    for (NSDictionary *route in rows) {
        if (![route[@"status"] isEqual:@"处理中"]) continue;
        if (active == 0) current = route;
        active++;
    }
    NSString *heading = active ? [NSString stringWithFormat:@"实时转发 · %lu 个处理中",(unsigned long)active] : @"实时转发";
    label(document,heading,NSMakeRect(6,y+4,width-80,17),[NSFont boldSystemFontOfSize:12],NSColor.labelColor);
    NSButton *all = button(document,@"全部 ›",NSMakeRect(width-59,y,57,23),self,@selector(toggleHistory:));
    all.accessibilityLabel = @"查看全部请求";
    all.bordered = NO;
    all.contentTintColor = NSColor.controlAccentColor;
    y += 28;
    if (!current) {
        label(document,@"暂无网关请求",NSMakeRect(6,y,width-12,19),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor);
        return [self pageWithDocument:document height:y+26];
    }
    QuotaPanelView *card = panel_view(NSMakeRect(0,y,width,58));
    card.fill = [NSColor colorWithWhite:0.965 alpha:1];
    card.cornerRadius = 12;
    [document addSubview:card];
    NSString *account = [current[@"accounts"] lastObject];
    NSString *model = [current[@"model"] length] ? current[@"model"] : @"请求";
    if (account && !active) {
        account = [account stringByReplacingOccurrencesOfString:@" [(][0-9]{3}[)]$" withString:@"" options:NSRegularExpressionSearch range:NSMakeRange(0,account.length)];
    }
    NSString *dest = account ?: (active ? @"分配中" : @"尚未转发");
    NSInteger code = [current[@"code"] integerValue];
    BOOL success = code >= 200 && code < 300 && ![current[@"status"] hasPrefix:@"已中断"];
    NSColor *color = active ? NSColor.systemBlueColor : (success ? NSColor.systemGreenColor : NSColor.systemRedColor);
    NSFont *font = [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold];
    label(card,model,NSMakeRect(12,9,133,18),font,NSColor.labelColor).toolTip = model;
    NSTextField *target = label(card,dest,NSMakeRect(width-118,9,106,18),font,NSColor.labelColor);
    target.toolTip = dest;
    target.alignment = NSTextAlignmentRight;
    forwardingLine(card,NSMakeRect(149,9,width-271,18),color,active>0);
    label(card,current[@"time"],NSMakeRect(12,32,90,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor);
    label(card,current[@"status"],NSMakeRect(110,32,width-122,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor).alignment = NSTextAlignmentRight;
    return [self pageWithDocument:document height:y+62];
}

- (NSView *)requestHistory {
    CGFloat width = PanelWidth-2*PanelInset;
    QuotaPanelView *document = panel_view(NSMakeRect(0,0,width,0));
    NSArray *rows = _model[@"panel"][@"routes"] ?: @[];
    NSString *speedHint = @"非推理输出 Token 数除以首末输出间隔";
    CGFloat y = 0;
    for (NSDictionary *route in rows) {
        BOOL expanded = _expandedRoute == [route[@"id"] unsignedIntegerValue];
        NSInteger code = [route[@"code"] integerValue];
        BOOL pending = [route[@"status"] isEqual:@"处理中"];
        NSColor *tint = pending ? NSColor.systemBlueColor : (code >= 200 && code < 300 && ![route[@"status"] hasPrefix:@"已中断"] ? NSColor.systemGreenColor : NSColor.systemRedColor);
        QuotaPanelView *dot = panel_view(NSMakeRect(7,y+10,7,7));
        dot.cornerRadius = 3.5;
        dot.fill = tint;
        [document addSubview:dot];
        NSString *model = [route[@"model"] length] ? route[@"model"] : @"请求";
        NSString *title = [NSString stringWithFormat:@"%@  ·  %@",model,route[@"time"]];
        NSButton *detail = button(document,title,NSMakeRect(20,y,width-24,26),self,@selector(toggleRoute:));
        detail.bordered = NO;
        detail.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
        detail.alignment = NSTextAlignmentLeft;
        detail.lineBreakMode = NSLineBreakByTruncatingTail;
        detail.identifier = [route[@"id"] stringValue];
        detail.image = [NSImage imageWithSystemSymbolName:expanded ? @"chevron.down" : @"chevron.right" accessibilityDescription:@"请求详情"];
        detail.imagePosition = NSImageRight;
        NSArray *accounts = route[@"accounts"];
        NSString *path = accounts.count ? [accounts componentsJoinedByString:@" → "] : @"尚未转发";
        label(document,path,NSMakeRect(20,y+26,width-160,17),[NSFont systemFontOfSize:12],NSColor.labelColor);
        label(document,route[@"status"],NSMakeRect(width-140,y+26,133,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor).alignment = NSTextAlignmentRight;
        y += 48;
        NSDictionary *usage = route[@"tokens"];
        if (usage) {
            NSString *counts = [NSString stringWithFormat:@"输入 %@  ·  输出 %@",usage[@"input"],usage[@"output"]];
            NSString *speed = [NSString stringWithFormat:@"%@ Token/s",usage[@"speed"] ?: @"—"];
            label(document,counts,NSMakeRect(20,y-3,width-135,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor).toolTip = counts;
            NSTextField *rate = label(document,speed,NSMakeRect(width-112,y-3,105,17),[NSFont monospacedDigitSystemFontOfSize:11 weight:NSFontWeightMedium],NSColor.secondaryLabelColor);
            rate.alignment = NSTextAlignmentRight;
            rate.toolTip = speedHint;
            y += 19;
        }
        if (expanded) {
            NSString *text = [NSString stringWithFormat:@"#%@  %@\n%@\n隐私脱敏 · %@",route[@"id"],route[@"strategy"] ?: @"尚未分配",path,route[@"privacy"] ?: @"尚未检测"];
            if ([route[@"request_size"] length]) text = [text stringByAppendingFormat:@"\n请求大小 · %@",route[@"request_size"]];
            if ([route[@"failure"] length]) text = [text stringByAppendingFormat:@"\n失败原因 · %@",route[@"failure"]];
            if (usage) text = [text stringByAppendingFormat:@"\n合计 %lld Token · 推理 %lld",
                [usage[@"input"] longLongValue]+[usage[@"output"] longLongValue],[usage[@"reasoning"] longLongValue]];
            NSTextField *info = [NSTextField wrappingLabelWithString:text];
            info.font = [NSFont systemFontOfSize:12];
            info.textColor = NSColor.secondaryLabelColor;
            CGFloat height = ceil([info.cell cellSizeForBounds:NSMakeRect(0,0,width-34,CGFLOAT_MAX)].height)+5;
            info.frame = NSMakeRect(20,y,width-34,height);
            [document addSubview:info];
            y += height;
        }
        NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(6,y,width-12,1)] autorelease];
        line.boxType = NSBoxSeparator;
        [document addSubview:line];
        y += 6;
    }
    if (!rows.count) {
        label(document,@"暂无网关请求",NSMakeRect(6,y+8,width-12,19),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor);
        y += 40;
    }
    CGFloat header = 34;
    CGFloat height = AccountsHeightLimit-header;
    QuotaPanelView *content = popover_surface(NSMakeRect(0,0,PanelWidth,AccountsTop+AccountsHeightLimit+35));
    [self addNavigationTo:content];
    [self addFooterTo:content y:AccountsTop+AccountsHeightLimit];
    NSButton *back = button(content,@"‹ 返回",NSMakeRect(PanelInset,AccountsTop,59,26),self,@selector(toggleHistory:));
    back.bordered = NO;
    back.contentTintColor = NSColor.controlAccentColor;
    label(content,@"全部请求",NSMakeRect(100,AccountsTop+4,PanelWidth-200,19),[NSFont boldSystemFontOfSize:13],NSColor.labelColor).alignment = NSTextAlignmentCenter;
    [document setFrameSize:NSMakeSize(width,MAX(y,height))];
    _scroll = panel_scroll(document,height);
    [_scroll setFrameOrigin:NSMakePoint(PanelInset,AccountsTop+header)];
    [content addSubview:_scroll];
    return content;
}

- (NSView *)pageWithDocument:(NSView *)document height:(CGFloat)y {
    [document setFrameSize:NSMakeSize(NSWidth(document.frame),y)];
    CGFloat height = MIN(AccountsHeightLimit,y);
    QuotaPanelView *content = popover_surface(NSMakeRect(0,0,PanelWidth,AccountsTop+height+35));
    [self addNavigationTo:content];
    [self addFooterTo:content y:AccountsTop+height];
    _scroll = panel_scroll(document, height);
    [content addSubview:_scroll];
    return content;
}

- (void)addAccount:(NSButton *)sender {
    [self showMenu:_model[@"panel"][@"additions"] from:sender belowButton:YES];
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
    QuotaPanelView *content = popover_surface(NSMakeRect(0, 0, 212, 86));
    label(content, [NSString stringWithFormat:@"切换到「%@」？", name], NSMakeRect(10, 8, 192, 21),
          [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold], NSColor.labelColor);
    label(content, _model[@"panel"][@"switch_message"], NSMakeRect(12, 33, 188, 18),
          [NSFont systemFontOfSize:12], NSColor.secondaryLabelColor);
    NSButton *cancel = button(content, @"取消", NSMakeRect(58, 53, 56, 24), self, @selector(cancelSwitch:));
    QuotaPanelView *primary = panel_view(NSMakeRect(116, 55, 84, 20));
    primary.fill = NSColor.controlAccentColor;
    primary.cornerRadius = 5;
    [content addSubview:primary];
    NSButton *confirm = button(primary, @"确认切换", primary.bounds, self, @selector(confirmSwitch:));
    cancel.controlSize = confirm.controlSize = NSControlSizeSmall;
    confirm.bordered = NO;
    confirm.contentTintColor = NSColor.whiteColor;
    confirm.identifier = target;
    _switchPopover = [[NSPopover alloc] init];
    _switchPopover.appearance = content.appearance;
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
    NSDictionary *account = nil;
    for (NSDictionary *candidate in self.accounts) {
        if ([candidate[@"name"] isEqualToString:sender.identifier]) { account = candidate; break; }
    }
    if (!account) return;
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
    [self showMenu:entries from:sender belowButton:YES];
}

- (void)rebuild {
    [self rebuildAtOffset:_scroll.contentView.bounds.origin.y];
}

- (void)rebuildAtOffset:(CGFloat)offset {
    BOOL editing = _search.currentEditor != nil && _page == 0;
    NSRange selection = _search.currentEditor.selectedRange;
    NSView *content = _page == 1 ? [self makeRoutes] : (_page == 2 ? [self makeSettings] : [self makeContent]);
    _popover.contentViewController.view = content;
    _popover.contentSize = content.frame.size;
    if (editing && _search.window) {
        [_search.window makeFirstResponder:_search];
        if (NSMaxRange(selection) <= _search.stringValue.length) _search.currentEditor.selectedRange = selection;
    }
    CGFloat limit = MAX(0, NSHeight(_scroll.documentView.frame) - NSHeight(_scroll.contentView.bounds));
    [_scroll.contentView scrollToPoint:NSMakePoint(0, MIN(offset, limit))];
    [_scroll reflectScrolledClipView:_scroll.contentView];
    if (_switchTarget) {
        _scroll.contentView.postsBoundsChangedNotifications = YES;
        [self positionSwitchPopover];
    }
}

- (void)addDetails:(NSDictionary *)account toRow:(NSView *)row {
    CGFloat width = NSWidth(row.frame);
    CGFloat y = NSHeight(row.frame);
    NSArray *windows = account[@"other"];
    // 单独的其他窗口已在主进度条显示。
    NSUInteger first = !account[@"weekly"] && !account[@"five_hour"] ? 1 : 0;
    for (NSUInteger index = first; index < windows.count; index += 2) {
        BOOL pair = index + 1 < windows.count;
        CGFloat full = width - 32;
        CGFloat meterWidth = pair ? (full - 16) / 2 : full;
        NSView *meters = panel_view(NSMakeRect(0, y, width, 48));
        quota_tile(meters, windows[index], NSMakeRect(16,0,meterWidth,46), @"暂无额度");
        if (pair) quota_tile(meters, windows[index + 1], NSMakeRect(32+meterWidth,0,meterWidth,46), @"暂无额度");
        [row addSubview:meters];
        y += 48;
    }
    if ([account[@"card_hint"] length]) {
        NSTextField *hint = label(row, account[@"card_hint"], NSMakeRect(13, y + 1, width - 26, 16),
                                  [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
        hint.toolTip = account[@"card_tooltip"];
        hint.accessibilityHelp = hint.toolTip;
        y += 26;
    }
    NSDictionary *panel = _model[@"panel"];
    if ([panel[@"gateway_running"] boolValue] && account[@"route_enabled"]) {
        BOOL included = [account[@"route_enabled"] boolValue];
        NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(13,y,width-26,1)] autorelease];
        line.boxType = NSBoxSeparator;
        [row addSubview:line];
        NSButton *route = [NSButton checkboxWithTitle:@"参与路由" target:self action:@selector(settingAction:)];
        route.identifier = [@"gateway-account:" stringByAppendingString:account[@"name"]];
        route.accessibilityLabel = [account[@"label"] stringByAppendingString:@"参与路由"];
        route.state = included;
        route.font = [NSFont systemFontOfSize:12];
        route.frame = NSMakeRect(12,y+4,110,24);
        [row addSubview:route];
        if (included && [panel[@"weighted"] boolValue]) {
            label(row,@"权重",NSMakeRect(width-146,y+8,36,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor);
            [self addWeightFor:account to:row right:width-13 y:y+4];
        }
        y += 33;
    }
    [row setFrameSize:NSMakeSize(width, y)];
}

- (void)controlTextDidChange:(NSNotification *)notification {
    if (notification.object == _search && _page == 0) {
        [self cancelSwitch:nil];
        [self filterAccounts:(TideList *)_scroll.documentView];
    }
}

- (void)filterAccounts:(TideList *)document {
    NSString *query = [_search.stringValue stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet];
    CGFloat y = 0;
    NSArray *accounts = self.accounts;
    for (NSUInteger i=0; i<accounts.count; i++) {
        NSDictionary *account = accounts[i];
        NSView *card = document.subviews[i];
        card.hidden = query.length && ![account[@"label"] localizedCaseInsensitiveContainsString:query] &&
            ![account[@"plan"] localizedCaseInsensitiveContainsString:query];
        if (card.hidden) continue;
        for (NSView *control in card.subviews) {
            if ([control isKindOfClass:TideGrip.class]) control.hidden = query.length > 0;
        }
        [card setFrameOrigin:NSMakePoint(0,y)];
        y += NSHeight(card.frame) + AccountSpacing;
    }
    NSView *empty = document.subviews.lastObject;
    empty.hidden = y > 0;
    [document setFrameSize:NSMakeSize(NSWidth(document.frame),MAX(y,46))];
    [_scroll.contentView scrollToPoint:NSZeroPoint];
    _scroll.hasVerticalScroller = y > NSHeight(_scroll.frame);
}

- (NSView *)makeContent {
    NSDictionary *panel = _model[@"panel"];
    CGFloat panelWidth = PanelWidth;
    CGFloat width = panelWidth - PanelInset * 2;
    TideList *document = [[[TideList alloc] initWithFrame:NSMakeRect(0,0,width,0)] autorelease];
    document.controller = self;
    document.pinned = [[self.accounts firstObject][@"selected"] boolValue];
    [document registerForDraggedTypes:@[AccountDragType]];
    CGFloat y = 0;
    for (NSDictionary *account in self.accounts) {
        BOOL dual = account[@"weekly"] && account[@"five_hour"];
        BOOL needsAuth = [account[@"auth_required"] boolValue];
        BOOL resumeAuth = [account[@"resume_auth"] boolValue];
        BOOL hasStatus = [account[@"cached"] boolValue] || needsAuth;
        CGFloat tileY = hasStatus ? 54 : 35;
        CGFloat tileHeight = TileHeight;
        CGFloat baseHeight = tileY + tileHeight + 6;
        QuotaPanelView *row = panel_view(NSMakeRect(0, y, width, baseHeight));
        row.identifier = account[@"name"];
        NSString *name = account[@"label"];
        NSMutableArray *meta = [NSMutableArray array];
        BOOL active = [account[@"active"] boolValue];

        if ([account[@"cached"] boolValue]) [meta addObject:@"缓存"];
        if (needsAuth) [meta addObject:@"需重新授权"];
        BOOL pinned = [account[@"selected"] boolValue];
        NSString *plan = account[@"plan"];
        CGFloat top = 8;
        row.fill = active ? [NSColor colorWithRed:0.93 green:0.96 blue:1 alpha:1] : [NSColor colorWithWhite:0.965 alpha:1];
        row.cornerRadius = 11;
        if (!pinned) {
            TideGrip *grip = [[[TideGrip alloc] initWithFrame:NSMakeRect(4,6,20,24)] autorelease];
            grip.image = account_symbol(@"grip",NO);
            grip.contentTintColor = NSColor.tertiaryLabelColor;
            grip.toolTip = @"拖动调整显示顺序";
            [row addSubview:grip];
        }
        CGFloat left = (pinned ? 12 : 26) + (active ? 20 : 0);
        CGFloat tileWidth = dual ? (width - 42) / 2 : width - 26;
        CGFloat moreX = active && !needsAuth && !resumeAuth ? width - 36 : width - 108;
        CGFloat right = moreX - 3;
        CGFloat headingWidth = right - left - 21;
        NSFont *planFont = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
        CGFloat planWidth = plan.length ? MIN(76, ceil([plan sizeWithAttributes:@{NSFontAttributeName:planFont}].width) + 14) : 0;
        NSFont *nameFont = [NSFont systemFontOfSize:15 weight:NSFontWeightSemibold];
        CGFloat naturalWidth = ceil([name sizeWithAttributes:@{NSFontAttributeName:nameFont}].width) + 5;
        if (active) {
            NSImageView *check = [NSImageView imageViewWithImage:[NSImage imageWithSystemSymbolName:@"checkmark.circle.fill" accessibilityDescription:@"当前登录"]];
            check.frame = NSMakeRect(left-20, top + 1, 18, 18);
            check.contentTintColor = NSColor.systemBlueColor;
            [row addSubview:check];
        }
        CGFloat nameWidth = MIN(headingWidth - planWidth - 4, naturalWidth);
        NSTextField *heading = label(row, name, NSMakeRect(left, top, nameWidth, 21), nameFont,
                                      needsAuth ? NSColor.systemRedColor : (active ? NSColor.systemBlueColor : NSColor.labelColor));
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
        NSString *summary = quota_tile(row, dual ? account[@"weekly"] : account[@"summary"], NSMakeRect(width - tileWidth - 13, tileY, tileWidth, tileHeight), emptyCaption);
        if (dual) {
            NSString *shortWindow = quota_tile(row, account[@"five_hour"], NSMakeRect(13, tileY, tileWidth, tileHeight), emptyCaption);
            summary = [NSString stringWithFormat:@"%@，%@", shortWindow, summary];
        }
        NSString *subtitle = [meta componentsJoinedByString:@" · "];
        row.accessibilityRole = NSAccessibilityGroupRole;
        row.accessibilityLabel = [NSString stringWithFormat:@"%@，%@，%@", name, plan ?: @"", summary];
        if (active) row.accessibilityLabel = [row.accessibilityLabel stringByAppendingString:@"，当前登录"];
        NSButton *more = button(row, @"•••", NSMakeRect(moreX, 6, 28, 23), self, @selector(more:));
        more.bordered = NO;
        more.identifier = row.identifier;
        more.accessibilityLabel = [name stringByAppendingString:@"的更多操作"];
        more.toolTip = more.accessibilityLabel;
        for (NSDictionary *entry in account[@"actions"]) {
            NSString *action = entry[@"action"];
            BOOL pin = [action hasPrefix:@"select:"];
            BOOL reauthorize = (needsAuth || resumeAuth) && [action hasPrefix:@"reauthorize:"];
            if (!pin && !reauthorize && (resumeAuth || ![action hasPrefix:@"activate:"])) continue;
            NSString *title = pin ? @"置顶" : @"切换登录";
            if (reauthorize) title = resumeAuth ? @"继续授权" : @"重新授权";
            NSButton *control;
            if (pin) {
                NSImage *icon = account_symbol(@"pin",NO);
                control = [NSButton buttonWithImage:icon target:self action:@selector(performAccountAction:)];
                control.frame = NSMakeRect(nextX, top, 19, 20);
                control.bordered = NO;
                control.contentTintColor = NSColor.secondaryLabelColor;
                [row addSubview:control];
            } else {
                control = button(row, reauthorize ? title : [title stringByAppendingString:@" ›"],
                                 NSMakeRect(width - 77, 6, 70, 23), self,
                                 reauthorize ? @selector(performAccountAction:) : @selector(requestSwitch:));
                control.enabled = resumeAuth || ![panel[@"account_busy"] boolValue];
                control.bordered = NO;
                control.wantsLayer = YES;
                control.layer.cornerRadius = 5;
                control.layer.borderWidth = 0.7;
                NSColor *border = NSColor.separatorColor;
                if (reauthorize) {
                    control.contentTintColor = NSColor.systemRedColor;
                    border = [NSColor.systemRedColor colorWithAlphaComponent:control.enabled ? 0.65 : 0.25];
                }
                control.layer.borderColor = border.CGColor;
                control.controlSize = NSControlSizeSmall;
                control.font = [NSFont systemFontOfSize:10 weight:NSFontWeightMedium];
            }
            control.identifier = reauthorize && resumeAuth ? [@"reopen-login:" stringByAppendingString:row.identifier] : action;
            control.accessibilityLabel = [NSString stringWithFormat:@"%@ %@", title, name];
            control.toolTip = pin ? @"移到首行并在菜单栏显示此账号的额度" : control.accessibilityLabel;
        }
        if (subtitle.length) {
            NSTextField *status = label(row, subtitle, NSMakeRect(14, 33, width - 28, 16),
                  [NSFont systemFontOfSize:11], NSColor.secondaryLabelColor);
            if (status.cell.cellSize.width <= NSWidth(status.frame)) status.toolTip = nil;
        }
        if (pinned) {
            NSImage *icon = account_symbol(@"pin",YES);
            NSImageView *pin = [NSImageView imageViewWithImage:icon];
            pin.frame = NSMakeRect(nextX + 1, top + 2, 16, 16);
            pin.contentTintColor = NSColor.controlAccentColor;
            [row addSubview:pin];
            row.accessibilityLabel = [row.accessibilityLabel stringByAppendingString:@"，已置顶"];
        }
        row.layer.masksToBounds = YES;
        [self addDetails:account toRow:row];
        [document addSubview:row];
        y += NSHeight(row.frame);
        y += AccountSpacing;
    }
    QuotaPanelView *slot = panel_view(NSZeroRect);
    slot.cornerRadius = 11;
    slot.fill = [NSColor.controlAccentColor colorWithAlphaComponent:0.09];
    slot.hidden = YES;
    [document addSubview:slot];
    document.placeholder = slot;
    if (!self.accounts.count) {
        label(document, @"暂无监控账号", NSMakeRect(10, 15, width - 20, 20),
              [NSFont systemFontOfSize:13], NSColor.secondaryLabelColor);
        y = RowHeight;
    }
    [document setFrameSize:NSMakeSize(width, y)];
    CGFloat displayHeight = MIN(y, AccountsHeightLimit);
    CGFloat footerY = AccountsTop + displayHeight;
    QuotaPanelView *content = popover_surface(NSMakeRect(0, 0, panelWidth, footerY + 34));
    [self addNavigationTo:content];
    _scroll = panel_scroll(document, displayHeight);
    [content addSubview:_scroll];
    if (self.accounts.count >= 5) {
        label(document,@"没有匹配的账号",NSMakeRect(12,12,width-24,20),[NSFont systemFontOfSize:13],NSColor.secondaryLabelColor).hidden = YES;
        [self filterAccounts:document];
    }
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) status = @"正在刷新…";
    else if ([panel[@"updated"] length]) status = [@"更新于 " stringByAppendingString:panel[@"updated"]];
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分查询失败"];
    else if (self.accounts.count && ![panel[@"active"] length]) status = [status stringByAppendingString:@" · 当前登录未匹配"];
    if (![panel[@"notice"] length]) label(content, status, NSMakeRect(PanelInset + 90, footerY + 10, width - 149, 16),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor).alignment = NSTextAlignmentCenter;
    [self addFooterTo:content y:footerY];
    return content;
}

@end
