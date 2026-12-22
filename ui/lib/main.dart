import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'gallery.dart';
import 'graphite_zen.dart';
import 'linked_servers.dart';
import 'window_frame.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(
    MaterialApp(
      title: 'PWK',
      debugShowCheckedModeBanner: false,
      theme: Zen.theme,
      home: const Scaffold(body: Desktop()),
    ),
  );
}

enum _Reachability { checking, reachable, unreachable }

class Desktop extends StatefulWidget {
  const Desktop({super.key});

  @override
  State<Desktop> createState() => _DesktopState();
}

class _DesktopState extends State<Desktop> {
  LinkedServerStore? _store;
  List<LinkedServer> _servers = [];
  final _statuses = <String, _Reachability>{};
  final _startupChecks = <ServerPing>{};
  final _url = TextEditingController();
  final _alias = TextEditingController();
  final _settingsFocus = FocusNode();
  final _galleryItemFocus = FocusNode();
  bool _linking = false;
  bool _gallery = false;
  Timer? _debounce;
  ServerPing? _draftPing;
  String? _verifiedUrl;
  String? _saveError;

  @override
  void initState() {
    super.initState();
    try {
      _store = LinkedServerStore.open();
      _servers = _store!.list();
    } catch (error) {
      debugPrint('Load linked servers: $error');
      _store?.close();
      _store = null;
    }
    _checkServers();
  }

  void _cancelStartupChecks() {
    for (final check in _startupChecks) {
      check.cancel();
    }
    _startupChecks.clear();
  }

  void _checkServers() {
    _statuses.clear();
    for (final server in _servers) {
      final ping = ServerPing();
      _startupChecks.add(ping);
      unawaited(
        ping.check(server.baseUrl).then((reachable) {
          if (_startupChecks.remove(ping) && mounted) {
            setState(
              () => _statuses[server.uid] = reachable
                  ? _Reachability.reachable
                  : _Reachability.unreachable,
            );
          }
        }),
      );
    }
  }

  void _cancelDraftCheck() {
    _debounce?.cancel();
    _draftPing?.cancel();
    _draftPing = null;
  }

  void _editUrl(String text) {
    _cancelDraftCheck();
    setState(() {
      _verifiedUrl = null;
      _saveError = null;
    });
    final base = linkServerBaseUrl(text);
    if (base == null) return;
    _debounce = Timer(const Duration(milliseconds: 300), () async {
      final ping = _draftPing = ServerPing();
      final reachable = await ping.check(base);
      if (!mounted || !identical(ping, _draftPing)) return;
      _draftPing = null;
      if (reachable) setState(() => _verifiedUrl = base);
    });
  }

  void _openLink() {
    _cancelStartupChecks();
    setState(() => _linking = true);
  }

  void _save() {
    final base = _verifiedUrl;
    if (base == null) return;
    try {
      final server = _store!.add(base, _alias.text.trim());
      _cancelDraftCheck();
      _url.clear();
      _alias.clear();
      setState(() {
        _verifiedUrl = null;
        _saveError = null;
        _servers.add(server);
        _linking = false;
        _checkServers();
      });
    } on AlreadyLinked {
      setState(() => _saveError = 'This server is already linked.');
    } catch (error) {
      debugPrint('Save linked server: $error');
      setState(
        () => _saveError = "Couldn't save this server to the desktop database.",
      );
    }
  }

  @override
  void dispose() {
    _cancelStartupChecks();
    _cancelDraftCheck();
    _url.dispose();
    _alias.dispose();
    _settingsFocus.dispose();
    _galleryItemFocus.dispose();
    _store?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      return WindowFrame(
        badge: _gallery
            ? ZenPill(
                constraints.maxWidth < 480
                    ? 'Gallery'
                    : 'Design System & Components',
              )
            : _linking && _servers.isEmpty
            ? const ZenPill(
                'No servers linked',
                tone: ZenTone.caution,
                dot: true,
              )
            : null,
        action: _gallery
            ? ZenButton(
                'Back',
                height: 36,
                icon: Icons.arrow_back,
                onPressed: () => setState(() => _gallery = false),
              )
            : MenuAnchor(
                childFocusNode: _settingsFocus,
                style: const MenuStyle(
                  backgroundColor: WidgetStatePropertyAll(Zen.high),
                ),
                menuChildren: [
                  MenuItemButton(
                    focusNode: _galleryItemFocus,
                    onPressed: () => setState(() => _gallery = true),
                    child: const Text('Gallery'),
                  ),
                ],
                builder: (context, controller, child) {
                  void open() {
                    controller.open();
                    WidgetsBinding.instance.addPostFrameCallback((_) {
                      if (mounted && controller.isOpen) {
                        _galleryItemFocus.requestFocus();
                      }
                    });
                  }

                  return CallbackShortcuts(
                    bindings: {
                      const SingleActivator(LogicalKeyboardKey.arrowDown): open,
                    },
                    child: IconButton(
                      focusNode: _settingsFocus,
                      tooltip: 'Settings',
                      icon: const Icon(Icons.settings_outlined, size: 18),
                      onPressed: () =>
                          controller.isOpen ? controller.close() : open(),
                    ),
                  );
                },
              ),
        child: _gallery
            ? const Gallery()
            : _linking
            ? _linkPage()
            : _servers.isEmpty
            ? _welcome()
            : _workspace(),
      );
    },
  );

  Widget _centered(double width, Widget child) => LayoutBuilder(
    builder: (context, constraints) => SingleChildScrollView(
      padding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          minHeight: math.max(0, constraints.maxHeight - 48),
        ),
        child: Center(
          child: ConstrainedBox(
            constraints: BoxConstraints(maxWidth: width),
            child: child,
          ),
        ),
      ),
    ),
  );

  Widget _welcome() => _centered(
    768,
    Column(
      mainAxisSize: MainAxisSize.min,
      spacing: 16,
      children: [
        const ZenTile(64, child: ZenEnso(36, color: Zen.onPrimaryContainer)),
        const Text(
          'Welcome to pwk',
          style: Zen.headline,
          textAlign: TextAlign.center,
        ),
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 448),
          child: Text(
            _store == null
                ? "Couldn't open the desktop database. Check the application log and restart PWK."
                : "You don't have any linked servers yet",
            style: Zen.body.copyWith(color: Zen.muted),
            textAlign: TextAlign.center,
          ),
        ),
        ZenButton(
          'Link Server',
          icon: Zen.addLink,
          kind: ZenAction.primary,
          height: 42,
          onPressed: _store == null ? null : _openLink,
        ),
      ],
    ),
  );

  Widget _linkPage() => _centered(
    672,
    Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      spacing: 24,
      children: [
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          spacing: 8,
          children: [
            const Text('Link your PWK servers', style: Zen.headline),
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 510),
              child: Text(
                'pwk connects exclusively to PWK servers to run Huddles, stream tool calls, and sync workspace state. Link one or more PWK servers to begin.',
                style: Zen.body.copyWith(color: Zen.muted),
              ),
            ),
          ],
        ),
        ZenPanel(
          padding: const EdgeInsets.all(24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            spacing: 24,
            children: [
              const Row(
                spacing: 12,
                children: [
                  ZenTile(
                    40,
                    child: Icon(
                      Zen.dns,
                      size: 18,
                      color: Zen.onPrimaryContainer,
                    ),
                  ),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('Connect a PWK server', style: Zen.title),
                        Text(
                          'Enter your PWK server URL and an optional alias.',
                          style: Zen.small,
                        ),
                      ],
                    ),
                  ),
                  ZenPill('PWK v2+'),
                ],
              ),
              LayoutBuilder(
                builder: (context, constraints) {
                  final url = ZenField(
                    'PWK Server URL',
                    controller: _url,
                    hint: 'https://pwk.your-domain.dev:8443',
                    prefix: _verifiedUrl == null
                        ? const Icon(Zen.link, size: 18)
                        : const ZenDot(Zen.success),
                    description: _verifiedUrl == null
                        ? null
                        : 'Server responded to the ping',
                    mono: true,
                    keyboardType: TextInputType.url,
                    onChanged: _editUrl,
                  );
                  final alias = ZenField(
                    'Server Alias (optional)',
                    controller: _alias,
                    hint: 'e.g. prod-west',
                    prefix: const Icon(Zen.labelIcon, size: 16),
                  );
                  return MediaQuery.sizeOf(context).width >= 768
                      ? Row(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          spacing: 12,
                          children: [
                            Expanded(child: url),
                            SizedBox(
                              width: (constraints.maxWidth - 24) / 3,
                              child: alias,
                            ),
                          ],
                        )
                      : Column(spacing: 12, children: [url, alias]);
                },
              ),
              Wrap(
                alignment: WrapAlignment.end,
                spacing: 8,
                runSpacing: 8,
                children: [
                  const ZenButton('Verify', height: 36),
                  ZenButton(
                    'Link PWK server',
                    height: 36,
                    icon: Zen.addLink,
                    kind: ZenAction.primary,
                    onPressed: _verifiedUrl == null ? null : _save,
                  ),
                ],
              ),
              if (_saveError != null)
                Semantics(
                  liveRegion: true,
                  child: Text(
                    _saveError!,
                    style: Zen.small.copyWith(color: Zen.error),
                  ),
                ),
            ],
          ),
        ),
      ],
    ),
  );

  Widget _workspace() => LayoutBuilder(
    builder: (context, constraints) => Padding(
      padding: const EdgeInsets.all(8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        spacing: 8,
        children: [
          SizedBox(
            width: math.min(320, constraints.maxWidth * .4),
            child: ZenPanel(
              padding: const EdgeInsets.all(8),
              child: ListView(
                children: [
                  const Text('Huddles', style: Zen.title),
                  Text(
                    'No Huddles to display',
                    style: Zen.small.copyWith(color: Zen.muted),
                  ),
                  const SizedBox(height: 12),
                  const Text('Linked servers', style: Zen.title),
                  const SizedBox(height: 8),
                  Align(
                    alignment: Alignment.centerLeft,
                    child: ZenButton(
                      'Link more',
                      height: 36,
                      icon: Zen.addLink,
                      kind: ZenAction.primary,
                      onPressed: _openLink,
                    ),
                  ),
                  for (final server in _servers)
                    Padding(
                      padding: const EdgeInsets.only(top: 8),
                      child: _serverStatus(server),
                    ),
                ],
              ),
            ),
          ),
          Expanded(
            child: ZenPanel(
              child: Center(
                child: Text(
                  'No conversation open',
                  style: Zen.body.copyWith(color: Zen.muted),
                  textAlign: TextAlign.center,
                ),
              ),
            ),
          ),
          const SizedBox(width: 56, child: ZenPanel(child: SizedBox.expand())),
        ],
      ),
    ),
  );

  Widget _serverStatus(LinkedServer server) {
    final (label, tone) = switch (_statuses[server.uid] ??
        _Reachability.checking) {
      _Reachability.checking => ('Checking…', ZenTone.neutral),
      _Reachability.reachable => ('Reachable', ZenTone.positive),
      _Reachability.unreachable => ('Unreachable', ZenTone.negative),
    };
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      spacing: 4,
      children: [
        Text(server.label),
        ZenPill(label, tone: tone, dot: true),
      ],
    );
  }
}
