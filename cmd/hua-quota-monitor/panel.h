#import <AppKit/AppKit.h>

NSMenu *quota_menu_for_entries(NSArray *items);

@interface TideTextField : NSTextField
@end

@interface QuotaPanelController : NSObject
- (instancetype)initWithButton:(NSStatusBarButton *)button;
- (void)showRoutes;
- (void)updateModel:(NSDictionary *)model;
@end
