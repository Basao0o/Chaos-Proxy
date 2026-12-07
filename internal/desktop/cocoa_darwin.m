//go:build darwin

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern void goOnDesktopQuit(void);

@interface ChaosAppDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate>
@property (nonatomic, strong) NSWindow *window;
@property (nonatomic, strong) WKWebView *webView;
@property (nonatomic, strong) NSStatusItem *statusItem;
@property (nonatomic, copy) NSString *targetURL;
@property (nonatomic, copy) NSString *windowTitle;
@property (nonatomic, assign) int width;
@property (nonatomic, assign) int height;
@end

@implementation ChaosAppDelegate

- (void)showMainWindow:(id)sender {
	if (self.window != nil) {
		if ([self.window isMiniaturized]) {
			[self.window deminiaturize:nil];
		}
		[self.window makeKeyAndOrderFront:nil];
		[NSApp activateIgnoringOtherApps:YES];
	}
}

- (void)reloadWebView:(id)sender {
	if (self.webView != nil) {
		[self.webView reload];
	}
}

- (void)setupStatusBarItem {
	self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
	if (self.statusItem.button != nil) {
		self.statusItem.button.title = @"⚡ Chaos";
	}

	NSMenu *statusMenu = [[NSMenu alloc] initWithTitle:@"Chaos Proxy"];
	NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:@"Show Chaos Proxy Window"
	                                                  action:@selector(showMainWindow:)
	                                           keyEquivalent:@""];
	[openItem setTarget:self];
	[statusMenu addItem:openItem];

	NSMenuItem *reloadItem = [[NSMenuItem alloc] initWithTitle:@"Reload Dashboard"
	                                                    action:@selector(reloadWebView:)
	                                             keyEquivalent:@""];
	[reloadItem setTarget:self];
	[statusMenu addItem:reloadItem];

	[statusMenu addItem:[NSMenuItem separatorItem]];
	[statusMenu addItemWithTitle:@"Quit Chaos Proxy"
	                      action:@selector(terminate:)
	               keyEquivalent:@"q"];

	self.statusItem.menu = statusMenu;
}

- (void)setupMenuBar {
	NSMenu *menubar = [[NSMenu alloc] init];

	// App Menu
	NSMenuItem *appMenuItem = [[NSMenuItem alloc] init];
	[menubar addItem:appMenuItem];
	NSMenu *appMenu = [[NSMenu alloc] initWithTitle:@"Chaos Proxy"];
	[appMenu addItemWithTitle:@"About Chaos Proxy"
	                   action:@selector(orderFrontStandardAboutPanel:)
	            keyEquivalent:@""];
	[appMenu addItem:[NSMenuItem separatorItem]];
	[appMenu addItemWithTitle:@"Hide Chaos Proxy"
	                   action:@selector(hide:)
	            keyEquivalent:@"h"];
	[appMenu addItem:[NSMenuItem separatorItem]];
	[appMenu addItemWithTitle:@"Quit Chaos Proxy"
	                   action:@selector(terminate:)
	            keyEquivalent:@"q"];
	[appMenuItem setSubmenu:appMenu];

	// Edit Menu (enables Cmd+C, Cmd+V, Cmd+X, Cmd+A, Cmd+Z inside WKWebView)
	NSMenuItem *editMenuItem = [[NSMenuItem alloc] init];
	[menubar addItem:editMenuItem];
	NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
	[editMenu addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
	[editMenu addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"Z"];
	[editMenu addItem:[NSMenuItem separatorItem]];
	[editMenu addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
	[editMenu addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
	[editMenu addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
	[editMenu addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
	[editMenuItem setSubmenu:editMenu];

	// View Menu
	NSMenuItem *viewMenuItem = [[NSMenuItem alloc] init];
	[menubar addItem:viewMenuItem];
	NSMenu *viewMenu = [[NSMenu alloc] initWithTitle:@"View"];
	NSMenuItem *reloadItem = [[NSMenuItem alloc] initWithTitle:@"Reload"
	                                                    action:@selector(reloadWebView:)
	                                             keyEquivalent:@"r"];
	[reloadItem setTarget:self];
	[viewMenu addItem:reloadItem];
	[viewMenu addItemWithTitle:@"Toggle Full Screen"
	                    action:@selector(toggleFullScreen:)
	             keyEquivalent:@"f"];
	[viewMenuItem setSubmenu:viewMenu];

	// Window Menu
	NSMenuItem *winMenuItem = [[NSMenuItem alloc] init];
	[menubar addItem:winMenuItem];
	NSMenu *winMenu = [[NSMenu alloc] initWithTitle:@"Window"];
	[winMenu addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
	[winMenu addItemWithTitle:@"Close Window" action:@selector(performClose:) keyEquivalent:@"w"];
	[winMenuItem setSubmenu:winMenu];

	[NSApp setMainMenu:menubar];
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
	[self setupMenuBar];
	[self setupStatusBarItem];

	NSRect frame = NSMakeRect(0, 0, self.width, self.height);
	NSWindowStyleMask style = NSWindowStyleMaskTitled |
	                          NSWindowStyleMaskClosable |
	                          NSWindowStyleMaskMiniaturizable |
	                          NSWindowStyleMaskResizable;

	self.window = [[NSWindow alloc] initWithContentRect:frame
	                                          styleMask:style
	                                            backing:NSBackingStoreBuffered
	                                              defer:NO];
	[self.window setTitle:self.windowTitle];
	[self.window setMinSize:NSMakeSize(960, 620)];
	[self.window setAppearance:[NSAppearance appearanceNamed:NSAppearanceNameDarkAqua]];
	[self.window setTitlebarAppearsTransparent:YES];
	[self.window setBackgroundColor:[NSColor colorWithSRGBRed:0.031 green:0.039 blue:0.059 alpha:1.0]];
	[self.window setDelegate:self];

	WKWebViewConfiguration *config = [[WKWebViewConfiguration alloc] init];
	@try {
		[config.preferences setValue:@YES forKey:@"developerExtrasEnabled"];
	} @catch (NSException *exception) {
	}

	self.webView = [[WKWebView alloc] initWithFrame:[[self.window contentView] bounds]
	                                  configuration:config];
	[self.webView setAutoresizingMask:(NSViewWidthSizable | NSViewHeightSizable)];
	@try {
		[self.webView setValue:@NO forKey:@"drawsBackground"];
	} @catch (NSException *exception) {
	}

	NSURL *nsURL = [NSURL URLWithString:self.targetURL];
	if (nsURL != nil) {
		NSURLRequest *req = [NSURLRequest requestWithURL:nsURL];
		[self.webView loadRequest:req];
	}

	[[self.window contentView] addSubview:self.webView];
	[self.window center];
	[self.window makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
}

- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)sender {
	return YES;
}

- (void)applicationWillTerminate:(NSNotification *)notification {
	if (self.statusItem != nil) {
		[[NSStatusBar systemStatusBar] removeStatusItem:self.statusItem];
		self.statusItem = nil;
	}
	goOnDesktopQuit();
}

@end

void runCocoaDesktop(const char *cTitle, const char *cURL, int width, int height) {
	@autoreleasepool {
		NSApplication *app = [NSApplication sharedApplication];
		[app setActivationPolicy:NSApplicationActivationPolicyRegular];

		ChaosAppDelegate *delegate = [[ChaosAppDelegate alloc] init];
		delegate.windowTitle = [NSString stringWithUTF8String:cTitle];
		delegate.targetURL = [NSString stringWithUTF8String:cURL];
		delegate.width = width;
		delegate.height = height;

		[app setDelegate:delegate];
		[app run];
	}
}

void terminateCocoaDesktop(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		[NSApp terminate:nil];
	});
}
