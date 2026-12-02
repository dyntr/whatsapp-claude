// Native macOS window for the linking page, run by `osascript -l JavaScript - <url>`. Closing it ends this process.
ObjC.import('Cocoa');
ObjC.import('WebKit');

function run(argv) {
  const app = $.NSApplication.sharedApplication;
  app.setActivationPolicy($.NSApplicationActivationPolicyRegular);

  ObjC.registerSubclass({
    name: 'WCDelegate',
    protocols: ['NSWindowDelegate'],
    methods: { 'windowWillClose:': { types: ['void', ['id']], implementation: () => $.NSApplication.sharedApplication.terminate(null) } },
  });

  // The screen the mouse is on, not necessarily the main one.
  const m = $.NSEvent.mouseLocation, all = $.NSScreen.screens;
  let s = $.NSScreen.mainScreen.visibleFrame;
  for (let i = 0; i < all.count; i++) {
    const f = all.objectAtIndex(i).frame;
    if (m.x >= f.origin.x && m.x < f.origin.x + f.size.width && m.y >= f.origin.y && m.y < f.origin.y + f.size.height)
      s = all.objectAtIndex(i).visibleFrame;
  }
  const w = Math.min(1240, s.size.width * 0.86), h = Math.min(w * 0.62, s.size.height * 0.9);
  const rect = $.NSMakeRect(s.origin.x + (s.size.width - w) / 2, s.origin.y + (s.size.height - h) / 2, w, h);
  const style = $.NSWindowStyleMaskTitled | $.NSWindowStyleMaskClosable | $.NSWindowStyleMaskMiniaturizable |
    $.NSWindowStyleMaskResizable | $.NSWindowStyleMaskFullSizeContentView;
  const win = $.NSWindow.alloc.initWithContentRectStyleMaskBackingDefer(rect, style, $.NSBackingStoreBuffered, false);
  win.titlebarAppearsTransparent = true;
  win.titleVisibility = $.NSWindowTitleHidden;
  win.title = 'WhatsApp → Claude';
  win.movableByWindowBackground = true;
  win.releasedWhenClosed = false;
  win.minSize = $.NSMakeSize(820, 520);
  win.backgroundColor = $.NSColor.colorWithSRGBRedGreenBlueAlpha(10 / 255, 74 / 255, 60 / 255, 1);
  const delegate = $.WCDelegate.alloc.init;
  win.delegate = delegate;

  const view = $.WKWebView.alloc.initWithFrameConfiguration($.NSMakeRect(0, 0, w, h), $.WKWebViewConfiguration.alloc.init);
  view.setValueForKey($.NSNumber.numberWithBool(false), 'drawsBackground');
  win.contentView = view;
  view.loadRequest($.NSURLRequest.requestWithURL($.NSURL.URLWithString(argv[0])));

  const bar = $.NSMenu.alloc.init, item = $.NSMenuItem.alloc.init, menu = $.NSMenu.alloc.init;
  menu.addItemWithTitleActionKeyEquivalent('Close', 'performClose:', 'w');
  menu.addItemWithTitleActionKeyEquivalent('Quit', 'terminate:', 'q');
  item.submenu = menu;
  bar.addItem(item);
  app.mainMenu = bar;

  win.makeKeyAndOrderFront(null);
  app.activateIgnoringOtherApps(true);
  app.run;
}
