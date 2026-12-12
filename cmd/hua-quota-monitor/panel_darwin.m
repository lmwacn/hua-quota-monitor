#import "panel.h"
#include "_cgo_export.h"

static const CGFloat PanelWidth = 360;
static const CGFloat PanelInset = 11;
static const CGFloat AccountsTop = 76;
static const CGFloat AccountsHeightLimit = 416;
static const CGFloat RowHeight = 96;
static const CGFloat TileHeight = 46;


static const NSTimeInterval PageTransitionDuration = 0.18;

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
        } else {
            NSBezierPath *path = [NSBezierPath bezierPath];
            path.lineWidth = 1.4;
            [path moveToPoint:NSMakePoint(4,5)];
            [path lineToPoint:NSMakePoint(4,11)];
            [path moveToPoint:NSMakePoint(4,5)];
            [path curveToPoint:NSMakePoint(12,11) controlPoint1:NSMakePoint(4,9) controlPoint2:NSMakePoint(12,6)];
            [path stroke];
            for (NSValue *point in @[[NSValue valueWithPoint:NSMakePoint(4,3)], [NSValue valueWithPoint:NSMakePoint(4,13)], [NSValue valueWithPoint:NSMakePoint(12,13)]]) {
                NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(point.pointValue.x-1.8,point.pointValue.y-1.8,3.6,3.6)];
                dot.lineWidth = 1.3;
                [dot stroke];
                if (selected) [dot fill];
            }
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
        if (card == self.placeholder) continue;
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
        if (card == self.placeholder) continue;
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

@interface QuotaPanelController () <NSPopoverDelegate> {
    NSStatusBarButton *_button;
    NSPopover *_popover;
    NSDictionary *_model;
    NSScrollView *_scroll;
    id _localMonitor;
    id _globalMonitor;
    BOOL _trackingMenu;
    NSInteger _page;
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
    BOOL routesChanged = changed(@"routes") || changed(@"accounts") || changed(@"weighted");
    BOOL quotaChanged = changed(@"weighted") || changed(@"gateway_running") || changed(@"accounts") || changed(@"updated") || changed(@"account_busy") || changed(@"has_error") || changed(@"additions") || changed(@"switch_message");
    BOOL settingsChanged = changed(@"settings");
    BOOL updatingChanged = changed(@"updating");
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
        TideList *list = (TideList *)_scroll.documentView;
        if ([list isKindOfClass:TideList.class] && list.dragging) return event;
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
    [self stopOutsideMonitoring];
    _scroll = nil;
    _slideStart = 0;
    _page = 0;
    memset(_offsets, 0, sizeof(_offsets));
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
    quotaMenuAction("refresh");
}

- (NSArray *)accounts {
    return _model[@"panel"][@"accounts"] ?: @[];
}

- (void)selectPage:(NSSegmentedControl *)sender {
    NSInteger page = sender.selectedSegment;
    if (page < 0 || page > 2 || page == _page) return;
    [self cancelSwitch:nil];
    _offsets[_page] = _scroll.contentView.bounds.origin.y;
    _slideFrom = slide_position(_slideFrom, _page, _slideStart);
    _slideStart = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion ? 0 : NSProcessInfo.processInfo.systemUptime;
    _page = page;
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
    TidePageTabs *tabs = [TidePageTabs segmentedControlWithLabels:@[@"额度", @"路由", @"设置"]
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
    if ([operation isEqual:@"weighted"] || [operation hasPrefix:@"gateway-account:"] || [@[@"gateway-toggle",@"gateway-mask",@"balance"] containsObject:operation])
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
        NSDictionary *symbols = @{@"gateway-toggle":@"network", @"gateway-mask":@"lock.shield",
            @"model":@"cpu", @"gateway-desktop":@"desktopcomputer", @"gateway-profile":@"terminal",
            @"balance":@"menubar.rectangle", @"sync":@"arrow.triangle.2.circlepath"};
        NSString *symbol = symbols[op ?: @"model"];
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
        if ([op isEqual:@"gateway-toggle"] || [op isEqual:@"gateway-mask"] || [op isEqual:@"balance"]) {
            NSSwitch *control = [[[NSSwitch alloc] initWithFrame:NSMakeRect(width-46,row+4,36,22)] autorelease];
            control.controlSize = NSControlSizeSmall;
            control.state = [entry[@"checked"] boolValue];
            control.identifier = op;
            control.accessibilityLabel = name;
            control.target = self;
            control.action = @selector(settingAction:);
            if ([op isEqual:@"gateway-toggle"]) {
                label(card,@"本地网关",NSMakeRect(38,row+6,78,18),[NSFont boldSystemFontOfSize:13],NSColor.labelColor);
                NSString *state = [[name componentsSeparatedByString:@" · "] lastObject];
                NSColor *color = [state isEqual:@"异常"] ? NSColor.systemRedColor : (control.state ? [NSColor colorWithRed:0.04 green:0.48 blue:0.27 alpha:1] : NSColor.secondaryLabelColor);
                label(card,state,NSMakeRect(width-136,row+7,75,17),[NSFont systemFontOfSize:11 weight:NSFontWeightMedium],color).alignment = NSTextAlignmentRight;
            } else {
                label(card,name,NSMakeRect(38,row+6,width-96,18),[NSFont systemFontOfSize:13],NSColor.labelColor);
            }
            [card addSubview:control];
        } else if (op) {
            NSButton *control = [NSButton buttonWithTitle:name target:self action:@selector(settingAction:)];
            control.bordered = NO;
            control.image = [NSImage imageWithSystemSymbolName:@"chevron.right" accessibilityDescription:nil];
            control.imagePosition = NSImageRight;
            control.frame = NSMakeRect(36,row-3,width-48,rowHeight);
            control.alignment = NSTextAlignmentLeft;
            control.lineBreakMode = NSLineBreakByTruncatingTail;
            control.identifier = op;
            control.toolTip = name;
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
    NSMutableArray *gateway = [NSMutableArray array], *privacy = [NSMutableArray array], *clients = [NSMutableArray array], *other = [NSMutableArray array];
    NSString *status = @"本地网关";
    for (NSDictionary *entry in _model[@"panel"][@"settings"]) {
        if (entry[@"children"]) {
            status = entry[@"title"];
            for (NSDictionary *child in entry[@"children"]) {
                NSString *op = child[@"action"];
                if (child[@"children"]) continue;
                else if ([op isEqual:@"gateway-mask"] || [op hasPrefix:@"privacy-"]) [privacy addObject:child];
                else if ([op isEqual:@"gateway-desktop"] || [op isEqual:@"gateway-profile"]) [clients addObject:child];
                else if ([op isEqual:@"gateway-toggle"]) {
                    NSMutableDictionary *toggle = [[child mutableCopy] autorelease];
                    toggle[@"title"] = status;
                    [gateway addObject:toggle];
                } else if (!child[@"separator"]) [gateway addObject:child];
            }
        } else if (entry[@"action"] && ![@[@"quit",@"dashboard"] containsObject:entry[@"action"]]) [other addObject:entry];
    }
    CGFloat y = [self addSettingsGroup:nil entries:gateway accessory:nil to:document y:0];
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
    y = [self addSettingsGroup:@"隐私脱敏" entries:rules accessory:models to:document y:y];
    y = [self addSettingsGroup:@"客户端接入" entries:clients accessory:nil to:document y:y];
    y = [self addSettingsGroup:@"通用" entries:other accessory:nil to:document y:y];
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

- (NSView *)makeRoutes {
    CGFloat width = PanelWidth-2*PanelInset;
    QuotaPanelView *document = panel_view(NSMakeRect(0,0,width,0));
    NSArray *rows = _model[@"panel"][@"routes"] ?: @[];
    BOOL weighted = [_model[@"panel"][@"weighted"] boolValue];
    label(document,@"按权重分配新会话",NSMakeRect(6,5,width-62,19),[NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],NSColor.labelColor);
    NSSwitch *mode = [[[NSSwitch alloc] initWithFrame:NSMakeRect(width-45,3,36,22)] autorelease];
    mode.identifier = @"weighted";
    mode.accessibilityLabel = @"按权重分配新会话";
    mode.state = weighted;
    mode.target = self;
    mode.action = @selector(settingAction:);
    [document addSubview:mode];
    CGFloat y = 34;
    if (weighted) {
        for (NSDictionary *account in self.accounts) {
            if (![account[@"route_enabled"] boolValue]) continue;
            label(document,account[@"label"],NSMakeRect(7,y+4,width-115,19),[NSFont systemFontOfSize:13],NSColor.labelColor);
            [self addWeightFor:account to:document right:width-7 y:y];
            y += 30;
        }
        if (y == 34) {
            label(document,@"请先在额度页选择参与路由的账号",NSMakeRect(6,y,width-12,18),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor);
            y += 24;
        }
    }
    label(document,@"最近请求",NSMakeRect(6,y+4,width-12,17),[NSFont systemFontOfSize:11 weight:NSFontWeightSemibold],NSColor.secondaryLabelColor);
    y += 26;
    for (NSDictionary *route in rows) {
        NSString *title = [NSString stringWithFormat:@"#%@  %@", route[@"id"], route[@"model"]];
        label(document,title,NSMakeRect(6,y,width-90,18),[NSFont boldSystemFontOfSize:13],NSColor.labelColor);
        label(document,route[@"time"],NSMakeRect(width-75,y,69,18),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor).alignment = NSTextAlignmentRight;
        NSArray *accounts = route[@"accounts"];
        NSString *path = [accounts count] ? [accounts componentsJoinedByString:@" → "] : @"尚未转发";
        label(document,path,NSMakeRect(6,y+20,width-12,18),[NSFont systemFontOfSize:13],NSColor.labelColor);
        label(document,route[@"status"],NSMakeRect(6,y+40,width-12,17),[NSFont systemFontOfSize:11],NSColor.secondaryLabelColor);
        NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(6,y+61,width-12,1)] autorelease];
        line.boxType = NSBoxSeparator;
        [document addSubview:line];
        y+=69;
    }
    if (!rows.count) {
        label(document,@"暂无路由记录",NSMakeRect(6,y+6,width-12,20),[NSFont boldSystemFontOfSize:14],NSColor.labelColor);
        label(document,@"通过 Tide 网关发出请求后，可在这里查看处理账号。",NSMakeRect(6,y+29,width-12,20),[NSFont systemFontOfSize:12],NSColor.secondaryLabelColor);
    }
    return [self pageWithDocument:document height:rows.count ? y : y+62];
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
    NSView *content = _page == 1 ? [self makeRoutes] : (_page == 2 ? [self makeSettings] : [self makeContent]);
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

- (void)addDetails:(NSDictionary *)account toRow:(NSView *)row {
    CGFloat width = NSWidth(row.frame);
    CGFloat y = NSHeight(row.frame);
    NSArray *windows = account[@"other"];
    // 没有主周或五小时窗口时，首个其他窗口已显示在圆环中。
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
    if ([panel[@"gateway_running"] boolValue] && [panel[@"weighted"] boolValue] && [account[@"route_enabled"] boolValue]) {
        label(row,@"路由权重",NSMakeRect(13,y+4,90,17),[NSFont systemFontOfSize:11 weight:NSFontWeightMedium],NSColor.secondaryLabelColor);
        [self addWeightFor:account to:row right:width-13 y:y];
        y += 31;
    }
    [row setFrameSize:NSMakeSize(width, y)];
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
        BOOL canRoute = account[@"route_enabled"] != nil;
        CGFloat headingWidth = right - left - 21 - (canRoute ? 24 : 0);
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
        if (canRoute) {
            BOOL included = [account[@"route_enabled"] boolValue];
            NSString *title = [NSString stringWithFormat:@"%@%@本地路由", name, included ? @"：移出" : @"：加入"];
            NSImage *icon = account_symbol(@"branch",included);
            NSButton *route = [NSButton buttonWithImage:icon target:self action:@selector(settingAction:)];
            [route setButtonType:NSButtonTypePushOnPushOff];
            route.state = included;
            route.bordered = NO;
            route.frame = NSMakeRect(nextX+21,top-1,23,22);
            route.contentTintColor = included ? NSColor.controlAccentColor : NSColor.secondaryLabelColor;
            route.identifier = [@"gateway-account:" stringByAppendingString:row.identifier];
            route.accessibilityLabel = [NSString stringWithFormat:@"%@的本地路由",name];
            route.toolTip = title;
            [row addSubview:route];
        }
        NSString *emptyCaption = [account[@"unavailable"] boolValue] ? @"额度暂不可用" : @"暂无额度";
        NSString *summary = quota_tile(row, account[@"summary"], NSMakeRect(width - tileWidth - 13, tileY, tileWidth, tileHeight), emptyCaption);
        if (dual) {
            NSString *shortWindow = quota_tile(row, account[@"five_hour"], NSMakeRect(13, tileY, tileWidth, tileHeight), emptyCaption);
            summary = [NSString stringWithFormat:@"%@，%@", summary, shortWindow];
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
    NSString *status = @"等待首次刷新";
    if ([panel[@"updating"] boolValue]) status = @"正在刷新…";
    else if ([panel[@"updated"] length]) status = [@"更新于 " stringByAppendingString:panel[@"updated"]];
    if ([panel[@"has_error"] boolValue]) status = [status stringByAppendingString:@" · 部分查询失败"];
    else if (self.accounts.count && ![panel[@"active"] length]) status = [status stringByAppendingString:@" · 当前登录未匹配"];
    label(content, status, NSMakeRect(PanelInset + 90, footerY + 10, width - 149, 16),
          [NSFont systemFontOfSize:10], NSColor.secondaryLabelColor).alignment = NSTextAlignmentCenter;
    [self addFooterTo:content y:footerY];
    return content;
}

@end
