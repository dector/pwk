import 'package:material_ui/material_ui.dart';

import 'graphite_zen.dart';

const _pages = [
  'All Components',
  'Surface Elevation',
  'Color Roles',
  'Buttons',
  'Segmented Control',
  'Menus',
  'Status Pills',
  'Context Meter',
  'Typography',
  'Zen Motifs',
  'Inputs',
  'Huddle Queue',
  'Tool Call',
  'Approval Card',
  'Composer',
];

class Gallery extends StatefulWidget {
  const Gallery({super.key});

  @override
  State<Gallery> createState() => _GalleryState();
}

class _GalleryState extends State<Gallery> {
  final _url = TextEditingController(text: 'https://pwk-core-01.example:8443');
  final _alias = TextEditingController(text: 'core-01');
  final _message = TextEditingController();
  final _scroll = ScrollController();
  int _page = 0;
  String _section = 'Inbox';
  String _effort = 'HIGH';
  String _buttonFeedback = 'Try a button to preview its state.';
  String? _approval;
  String? _sendFeedback;
  bool _attached = true;

  @override
  void dispose() {
    _url.dispose();
    _alias.dispose();
    _message.dispose();
    _scroll.dispose();
    super.dispose();
  }

  void _select(int page) {
    if (page == _page) return;
    if (_scroll.hasClients) _scroll.jumpTo(0);
    setState(() => _page = page);
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final wide = constraints.maxWidth >= 740;
      final preview = Expanded(
        child: Scrollbar(
          controller: _scroll,
          child: SingleChildScrollView(
            controller: _scroll,
            padding: const EdgeInsets.fromLTRB(24, 24, 24, 32),
            child: Center(
              child: ConstrainedBox(
                constraints: BoxConstraints(maxWidth: _page == 0 ? 1280 : 760),
                child: _column([
                  if (_page != 0) Text(_pages[_page], style: Zen.headline),
                  switch (_page) {
                    0 => _overview(),
                    1 => _surfaces(),
                    2 => _colors(),
                    3 => ZenPanel(child: _buttons()),
                    4 => ZenPanel(
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: _switcher(),
                      ),
                    ),
                    5 => ZenPanel(
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: _modelPicker(),
                      ),
                    ),
                    6 => ZenPanel(
                      child: _wrap([..._pills(), const ZenPill('trunk')]),
                    ),
                    7 => const ZenPanel(
                      child: Align(
                        alignment: Alignment.centerLeft,
                        child: ZenMeter(18400, 50000),
                      ),
                    ),
                    8 => ZenPanel(child: _typography()),
                    9 => ZenPanel(child: _motifs()),
                    10 => ZenPanel(child: _inputs()),
                    11 => _queue(),
                    12 => _sectionPanel('', _toolCall()),
                    13 => _sectionPanel('', _approvalCard()),
                    _ => _sectionPanel('', _composer()),
                  },
                ], spacing: 16),
              ),
            ),
          ),
        ),
      );
      if (!wide) {
        return Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(24, 12, 24, 0),
              child: DropdownButtonFormField<int>(
                initialValue: _page,
                isExpanded: true,
                dropdownColor: Zen.high,
                decoration: const InputDecoration(
                  labelText: 'Preview component',
                ),
                items: [
                  for (final (i, label) in _pages.indexed)
                    DropdownMenuItem(value: i, child: Text(label)),
                ],
                onChanged: (page) {
                  if (page != null) _select(page);
                },
              ),
            ),
            preview,
          ],
        );
      }
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SizedBox(
            width: 176,
            child: ColoredBox(
              color: Zen.low,
              child: ListView(
                padding: const EdgeInsets.fromLTRB(12, 24, 12, 12),
                children: [
                  Padding(
                    padding: const EdgeInsets.only(bottom: 8),
                    child: _mono('COMPONENTS'),
                  ),
                  for (final (i, label) in _pages.indexed)
                    Semantics(
                      selected: _page == i,
                      child: TextButton(
                        style: TextButton.styleFrom(
                          foregroundColor: Zen.ink,
                          textStyle: Zen.label,
                          alignment: Alignment.centerLeft,
                          backgroundColor: _page == i
                              ? Zen.selected
                              : Colors.transparent,
                          minimumSize: const Size.fromHeight(34),
                          tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                          shape: RoundedRectangleBorder(
                            borderRadius: BorderRadius.circular(10),
                          ),
                        ),
                        onPressed: () => _select(i),
                        child: Text(label),
                      ),
                    ),
                ],
              ),
            ),
          ),
          preview,
        ],
      );
    },
  );

  Widget _overview() => _column([
    LayoutBuilder(
      builder: (context, constraints) => _pair(
        wide: constraints.maxWidth >= 960,
        leftFlex: 2,
        left: _column([
          const Text('Graphite Zen', style: Zen.headline),
          _copy(
            'Design system and components. Try the controls without changing your workspace.',
          ),
        ], spacing: 4),
        right: constraints.maxWidth >= 960
            ? _wrap(const [
                ZenPill('Graphite Neutral · Zen Nature'),
                ZenPill('Borderless · M3 Tonal'),
              ])
            : null,
      ),
    ),
    LayoutBuilder(
      builder: (context, constraints) => _pair(
        wide: constraints.maxWidth >= 550,
        leftFlex: 6,
        rightFlex: 5,
        left: _surfaces(),
        right: _colors(),
      ),
    ),
    LayoutBuilder(
      builder: (context, constraints) => _pair(
        wide: constraints.maxWidth >= 710,
        left: _sectionPanel(
          'Buttons, Controls & Status Pills',
          _column([
            _buttons(),
            _wrap([_switcher(), _modelPicker(), const ZenPill('trunk')]),
            _mono('STATUS PILLS & CONTEXT METER'),
            _wrap([..._pills(), const ZenMeter(18400, 50000)]),
          ]),
        ),
        right: _sectionPanel(
          'Typography, Zen Motifs & Inputs',
          _column([_typography(), _motifs(), _inputs()]),
        ),
      ),
    ),
    LayoutBuilder(
      builder: (context, constraints) => _pair(
        wide: constraints.maxWidth >= 1060,
        rightFlex: 2,
        left: _queue(),
        right: _sectionPanel(
          'Execution, Approval & Composer',
          _column([
            _copy('Sample data and local interactions only.'),
            LayoutBuilder(
              builder: (context, constraints) => _pair(
                wide: constraints.maxWidth >= 620,
                left: _toolCall(),
                right: _approvalCard(),
              ),
            ),
            _composer(),
          ]),
        ),
      ),
    ),
  ], spacing: 16);

  Widget _surfaces() => _sectionPanel(
    'Surface Elevation Ladder',
    _column([
      _copy('Six graphite tones separate surfaces without borders.'),
      _tiles([
        for (final (name, description, fill) in const [
          ('Lowest', 'Code, inputs', Zen.lowest),
          ('Base surface', 'App canvas', Zen.surface),
          ('Low', 'Panes, panels', Zen.low),
          ('Container', 'Prompts, pills', Zen.container),
          ('High', 'Composer, approval', Zen.high),
          ('Highest', 'Hover, meter track', Zen.highest),
        ])
          ZenPanel(
            color: fill,
            padding: const EdgeInsets.all(10),
            child: _column([
              Text(name, style: Zen.label),
              _mono(_hex(fill)),
              _copy(description),
            ], spacing: 2),
          ),
      ], targetWidth: 134),
    ]),
  );

  Widget _colors() => _sectionPanel(
    'Brand & Semantic Roles',
    _column([
      _copy('Slate accents paired with calm status colors.'),
      _tiles([
        for (final (name, fill, ink, accent) in const [
          ('Primary', Zen.primary, Zen.onPrimary, Zen.primary),
          (
            'Primary container',
            Zen.primaryContainer,
            Zen.onPrimaryContainer,
            Zen.primaryContainer,
          ),
          ('Secondary container', Zen.selected, Zen.ink, Zen.selected),
          (
            'Success',
            Zen.successContainer,
            Zen.onSuccessContainer,
            Zen.success,
          ),
          (
            'Warning',
            Zen.warningContainer,
            Zen.onWarningContainer,
            Zen.warning,
          ),
          ('Error', Zen.errorContainer, Zen.onErrorContainer, Zen.error),
        ])
          ZenPanel(
            color: fill,
            padding: const EdgeInsets.all(10),
            child: _column([
              Text(name, style: Zen.label.copyWith(color: ink)),
              _wrap([ZenDot(accent, size: 6), _mono(_hex(accent), ink)]),
            ], spacing: 4),
          ),
      ], targetWidth: 126),
    ]),
  );

  Widget _buttons() => _column([
    _wrap([
      ZenButton(
        'APPROVE & RUN ↗',
        kind: ZenAction.primary,
        onPressed: () => _button('Primary'),
      ),
      ZenButton(
        'DECLINE',
        kind: ZenAction.quiet,
        onPressed: () => _button('Quiet'),
      ),
      ZenButton('SECONDARY', onPressed: () => _button('Secondary')),
      ZenButton(
        'Workspace settings preview',
        icon: Icons.settings_outlined,
        iconOnly: true,
        onPressed: () => _button('Icon button'),
      ),
    ]),
    _copy(_buttonFeedback),
  ]);

  void _button(String name) => setState(
    () => _buttonFeedback =
        '$name${name == 'Icon button' ? '' : ' action'} selected.',
  );

  Widget _switcher() => ZenSwitcher(
    items: const ['Hierarchy', 'Inbox'],
    value: _section,
    onChanged: (value) => setState(() => _section = value),
  );

  Widget _modelPicker() => PopupMenuButton<String>(
    tooltip: 'Model effort',
    initialValue: _effort,
    itemBuilder: (_) => const [
      PopupMenuItem(value: 'LOW', child: Text('Low effort')),
      PopupMenuItem(value: 'MEDIUM', child: Text('Medium effort')),
      PopupMenuItem(value: 'HIGH', child: Text('High effort')),
    ],
    onSelected: (effort) => setState(() => _effort = effort),
    child: Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: ZenPill('6.2-sol+auto · $_effort  ▾'),
    ),
  );

  List<Widget> _pills() => [
    const ZenPill('WORKING', tone: ZenTone.positive, dot: true),
    const ZenPill('APPROVAL', tone: ZenTone.caution),
    _mono('BLOCKED', Zen.warning),
    const ZenPill('@rateLimit.ts'),
  ];

  Widget _typography() => _tiles([
    for (final (title, style, note) in const [
      ('Red Hat Text', Zen.heading, 'Headings · 600'),
      ('Instrument Sans', Zen.body, 'Body · 400 / 500'),
      ('Red Hat Mono', Zen.mono, 'Telemetry · 400 / 500'),
    ])
      ZenPanel(
        color: Zen.container,
        child: _column([Text(title, style: style), _mono(note)], spacing: 4),
      ),
  ], targetWidth: 155);

  Widget _motifs() => _tiles([
    ZenPanel(
      color: Zen.container,
      child: _wrap([
        const ZenTile(24, child: ZenEnso(16, color: Zen.onPrimaryContainer)),
        _mono('Ensō Reticle'),
      ]),
    ),
    ZenPanel(
      color: Zen.selected,
      motif: ZenMotif.brackets,
      child: _mono('Corner Brackets'),
    ),
    ZenPanel(
      color: Zen.container,
      motif: ZenMotif.contours,
      child: _mono('Contour Waves'),
    ),
  ], targetWidth: 145);

  Widget _inputs() => LayoutBuilder(
    builder: (context, constraints) => _pair(
      wide: constraints.maxWidth >= 470,
      leftFlex: 2,
      left: ZenField(
        'PWK Server URL',
        controller: _url,
        mono: true,
        prefix: const Icon(Zen.link, size: 16),
        keyboardType: TextInputType.url,
      ),
      right: ZenField(
        'Alias',
        controller: _alias,
        prefix: const Icon(Zen.labelIcon, size: 16),
      ),
    ),
  );

  Widget _queue() => ZenPanel(
    child: _column([
      _spread(
        const Text('Huddle Queue Items', style: Zen.title),
        _mono('[02]', Zen.warning),
      ),
      ZenPanel(
        color: Zen.selected,
        motif: ZenMotif.brackets,
        padding: const EdgeInsets.all(12),
        child: _column([
          _spread(
            const Text('Redis rate limiter', style: Zen.label),
            const ZenPill('APPROVAL', tone: ZenTone.caution),
          ),
          _spread(_mono('pwk-core-01', Zen.primary), _mono('NOW')),
        ], spacing: 4),
      ),
      ZenPanel(
        color: Zen.container,
        padding: const EdgeInsets.all(12),
        child: _column([
          _spread(
            const Text('Keyboard nav in table', style: Zen.label),
            const ZenPill('RUN', tone: ZenTone.positive, dot: true),
          ),
          _spread(_mono('web-console · 3/8'), _mono('2M')),
        ], spacing: 4),
      ),
    ]),
  );

  Widget _toolCall() => ZenPanel(
    color: Zen.lowest,
    child: _column([
      _spread(
        _mono('02  run_tests', Zen.ink),
        _mono('EXIT 0 · 1.28S', Zen.success),
      ),
      _mono(
        r'$ vitest run rateLimit.test.ts'
        '\n✓ 8 tests passed',
      ),
    ]),
  );

  Widget _approvalCard() => ZenPanel(
    color: Zen.high,
    motif: ZenMotif.brackets,
    child: _column([
      _wrap([
        const ZenDot(Zen.warning),
        _mono('APPROVAL REQUIRED', Zen.ink),
        const ZenPill('SHELL', tone: ZenTone.caution),
      ]),
      ZenPanel(
        color: Zen.lowest,
        padding: const EdgeInsets.all(12),
        child: _mono('kubectl apply -f k8s/redis-rate-limit.yaml', Zen.ink),
      ),
      _wrap([
        ZenButton(
          'APPROVE & RUN ↗',
          kind: ZenAction.primary,
          onPressed: () => setState(
            () => _approval = 'Approved in preview. Nothing was run.',
          ),
        ),
        ZenButton(
          'DECLINE',
          kind: ZenAction.quiet,
          onPressed: () => setState(() => _approval = 'Declined in preview.'),
        ),
      ]),
      if (_approval != null) _copy(_approval!),
    ]),
  );

  Widget _composer() => ZenPanel(
    color: Zen.high,
    child: _column([
      Semantics(
        label: 'Sample composer',
        child: TextField(
          controller: _message,
          minLines: 2,
          maxLines: 4,
          decoration: const InputDecoration(
            fillColor: Zen.high,
            hintText: 'Steer agent, @mention files, or queue the next task…',
          ),
          onChanged: (_) => setState(() => _sendFeedback = null),
        ),
      ),
      _wrap([
        ZenButton(
          'Toggle sample attachment',
          icon: Icons.add,
          iconOnly: true,
          onPressed: () => setState(() => _attached = !_attached),
        ),
        if (_attached) const ZenPill('@rateLimit.ts'),
      ]),
      _wrap([
        _modelPicker(),
        const ZenMeter(18400, 50000),
        ZenButton(
          'SEND ↗',
          kind: ZenAction.primary,
          onPressed: _message.text.trim().isEmpty
              ? null
              : () => setState(() {
                  _message.clear();
                  _sendFeedback = 'Message previewed. Nothing was sent.';
                }),
        ),
      ]),
      if (_sendFeedback != null) _copy(_sendFeedback!),
    ]),
  );
}

Widget _column(List<Widget> children, {double spacing = 12}) => Column(
  crossAxisAlignment: CrossAxisAlignment.stretch,
  mainAxisSize: MainAxisSize.min,
  spacing: spacing,
  children: children,
);

Widget _wrap(List<Widget> children) => Wrap(
  spacing: 8,
  runSpacing: 8,
  crossAxisAlignment: WrapCrossAlignment.center,
  children: children,
);

Widget _pair({
  required bool wide,
  required Widget left,
  Widget? right,
  int leftFlex = 1,
  int rightFlex = 1,
}) {
  if (right == null) return left;
  return wide
      ? Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          spacing: 16,
          children: [
            Expanded(flex: leftFlex, child: left),
            Expanded(flex: rightFlex, child: right),
          ],
        )
      : _column([left, right], spacing: 16);
}

Widget _tiles(List<Widget> children, {required double targetWidth}) =>
    LayoutBuilder(
      builder: (context, constraints) {
        final columns = (constraints.maxWidth / targetWidth).floor().clamp(
          1,
          3,
        );
        final width = (constraints.maxWidth - 8 * (columns - 1)) / columns;
        return Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final child in children) SizedBox(width: width, child: child),
          ],
        );
      },
    );

Widget _sectionPanel(String title, Widget child) => ZenPanel(
  child: _column([if (title.isNotEmpty) Text(title, style: Zen.title), child]),
);

Widget _spread(Widget first, Widget second) => Row(
  spacing: 8,
  children: [
    Expanded(child: first),
    second,
  ],
);
Widget _copy(String text) =>
    Text(text, style: Zen.small.copyWith(color: Zen.muted));
Widget _mono(String text, [Color color = Zen.muted]) =>
    Text(text, style: Zen.mono.copyWith(color: color));
String _hex(Color color) =>
    '#${(color.toARGB32() & 0xffffff).toRadixString(16).padLeft(6, '0').toUpperCase()}';
