import 'dart:math' as math;
import 'dart:ui' show SemanticsRole;

import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

abstract final class Zen {
  static const lowest = Color(0xff0a0b0c);
  static const surface = Color(0xff111214);
  static const low = Color(0xff191b1e);
  static const container = Color(0xff23262a);
  static const high = Color(0xff2e3237);
  static const highest = Color(0xff3a3f46);
  static const ink = Color(0xffeceef1);
  static const muted = Color(0xffb4bac2);
  static const outline = Color(0xff848b95);
  static const outlineVariant = Color(0xff32373f);
  static const primary = Color(0xffc8d0dc);
  static const onPrimary = Color(0xff16191d);
  static const primaryContainer = Color(0xff4e5b6e);
  static const onPrimaryContainer = Color(0xfff4f7fa);
  static const primaryHover = Color(0xff5b697e);
  static const secondary = Color(0xffb8c0cc);
  static const onSecondary = Color(0xff1d2128);
  static const selected = Color(0xff2f353e);
  static const tertiary = Color(0xffd5dce6);
  static const success = Color(0xff86b89a);
  static const successContainer = Color(0xff1f3027);
  static const onSuccessContainer = Color(0xffb6dec6);
  static const warning = Color(0xffe5b567);
  static const warningContainer = Color(0xff3b301e);
  static const onWarningContainer = Color(0xfff5d8a3);
  static const error = Color(0xffe57a72);
  static const errorContainer = Color(0xff361f1e);
  static const onErrorContainer = Color(0xfff5b7b1);

  static const body = TextStyle(
    fontFamily: 'Instrument Sans',
    fontSize: 14,
    height: 21 / 14,
  );
  static const small = TextStyle(
    fontFamily: 'Instrument Sans',
    fontSize: 13,
    height: 19 / 13,
  );
  static const headline = TextStyle(
    fontFamily: 'Red Hat Text',
    fontSize: 24,
    height: 32 / 24,
    letterSpacing: -.25,
  );
  static const heading = TextStyle(
    fontFamily: 'Red Hat Text',
    fontSize: 18,
    height: 24 / 18,
    letterSpacing: -.1,
  );
  static const title = TextStyle(
    fontFamily: 'Red Hat Text',
    fontSize: 15,
    height: 20 / 15,
  );
  static const label = TextStyle(
    fontFamily: 'Instrument Sans',
    fontWeight: FontWeight.w500,
    fontSize: 13,
    height: 18 / 13,
    letterSpacing: .1,
  );
  static const caption = TextStyle(
    fontFamily: 'Instrument Sans',
    fontWeight: FontWeight.w500,
    fontSize: 11,
    height: 16 / 11,
    letterSpacing: .5,
  );
  static const mono = TextStyle(
    fontFamily: 'Red Hat Mono',
    fontWeight: FontWeight.w500,
    fontSize: 11,
    height: 16 / 11,
    letterSpacing: .4,
  );

  static const addLink = IconData(0xe178, fontFamily: 'PWK Material Symbols');
  static const dns = IconData(0xe875, fontFamily: 'PWK Material Symbols');
  static const labelIcon = IconData(0xe893, fontFamily: 'PWK Material Symbols');
  static const link = IconData(0xe250, fontFamily: 'PWK Material Symbols');

  static ThemeData get theme {
    final base = ThemeData(
      brightness: Brightness.dark,
      fontFamily: 'Instrument Sans',
      scaffoldBackgroundColor: surface,
      colorScheme: const ColorScheme.dark(
        surface: surface,
        onSurface: ink,
        onSurfaceVariant: muted,
        primary: primary,
        onPrimary: onPrimary,
        primaryContainer: primaryContainer,
        onPrimaryContainer: onPrimaryContainer,
        secondary: secondary,
        onSecondary: onSecondary,
        secondaryContainer: selected,
        onSecondaryContainer: ink,
        tertiary: tertiary,
        error: error,
        errorContainer: errorContainer,
        onErrorContainer: onErrorContainer,
        outline: outline,
        outlineVariant: outlineVariant,
      ),
      popupMenuTheme: PopupMenuThemeData(
        color: high,
        surfaceTintColor: Colors.transparent,
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
        textStyle: label.copyWith(color: ink),
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: lowest,
        isDense: true,
        contentPadding: const EdgeInsets.symmetric(
          horizontal: 12,
          vertical: 10,
        ),
        hintStyle: body.copyWith(color: outline),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: BorderSide.none,
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: primary, width: 2),
        ),
      ),
    );
    return base.copyWith(
      textTheme: base.textTheme.copyWith(
        bodyMedium: body.copyWith(color: ink),
        bodySmall: small.copyWith(color: muted),
        titleMedium: title.copyWith(color: ink),
        labelLarge: label.copyWith(color: ink),
      ),
    );
  }
}

enum ZenAction { primary, secondary, quiet }

enum ZenTone { neutral, positive, caution, negative }

enum ZenMotif { enso, contours, brackets, grip }

class ZenButton extends StatelessWidget {
  const ZenButton(
    this.label, {
    super.key,
    this.onPressed,
    this.icon,
    this.iconOnly = false,
    this.kind = ZenAction.secondary,
    this.height = 32,
  });

  final String label;
  final VoidCallback? onPressed;
  final IconData? icon;
  final bool iconOnly;
  final ZenAction kind;
  final double height;

  @override
  Widget build(BuildContext context) {
    final (fill, hover, pressed, ink) = switch (kind) {
      ZenAction.primary => (
        Zen.primaryContainer,
        Zen.primaryHover,
        Zen.selected,
        Zen.onPrimaryContainer,
      ),
      ZenAction.secondary => (
        Zen.container,
        Zen.high,
        Zen.highest,
        iconOnly ? Zen.muted : Zen.ink,
      ),
      ZenAction.quiet => (Zen.highest, Zen.high, Zen.container, Zen.muted),
    };
    final style = ButtonStyle(
      textStyle: const WidgetStatePropertyAll(Zen.mono),
      visualDensity: VisualDensity.standard,
      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
      minimumSize: WidgetStatePropertyAll(Size(height, height)),
      padding: WidgetStatePropertyAll(
        EdgeInsets.symmetric(
          horizontal: iconOnly
              ? 0
              : kind == ZenAction.primary
              ? 24
              : 16,
        ),
      ),
      shape: WidgetStatePropertyAll(const StadiumBorder()),
      foregroundColor: WidgetStateProperty.resolveWith(
        (states) => states.contains(WidgetState.disabled) ? Zen.outline : ink,
      ),
      backgroundColor: WidgetStateProperty.resolveWith((states) {
        if (states.contains(WidgetState.disabled)) return Zen.container;
        if (states.contains(WidgetState.pressed)) return pressed;
        if (states.contains(WidgetState.hovered)) return hover;
        return fill;
      }),
      side: WidgetStateProperty.resolveWith(
        (states) => BorderSide(
          width: 2,
          color: states.contains(WidgetState.focused)
              ? Zen.primary
              : Colors.transparent,
        ),
      ),
    );
    final button = TextButton(
      onPressed: onPressed,
      style: style,
      child: iconOnly
          ? Icon(icon, size: 16, semanticLabel: label)
          : Row(
              mainAxisSize: MainAxisSize.min,
              spacing: 8,
              children: [if (icon != null) Icon(icon, size: 16), Text(label)],
            ),
    );
    return iconOnly
        ? Tooltip(message: label, excludeFromSemantics: true, child: button)
        : button;
  }
}

class ZenPill extends StatelessWidget {
  const ZenPill(
    this.text, {
    super.key,
    this.tone = ZenTone.neutral,
    this.dot = false,
  });
  final String text;
  final ZenTone tone;
  final bool dot;

  @override
  Widget build(BuildContext context) {
    final (fill, ink, accent) = switch (tone) {
      ZenTone.neutral => (Zen.container, Zen.muted, Zen.outline),
      ZenTone.positive => (
        Zen.successContainer,
        Zen.onSuccessContainer,
        Zen.success,
      ),
      ZenTone.caution => (
        Zen.warningContainer,
        Zen.onWarningContainer,
        Zen.warning,
      ),
      ZenTone.negative => (Zen.errorContainer, Zen.onErrorContainer, Zen.error),
    };
    return DecoratedBox(
      decoration: BoxDecoration(
        color: fill,
        borderRadius: BorderRadius.circular(20),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          spacing: 6,
          children: [
            if (dot) ZenDot(accent, size: 6),
            Flexible(
              child: Text(text, style: Zen.mono.copyWith(color: ink)),
            ),
          ],
        ),
      ),
    );
  }
}

class ZenDot extends StatelessWidget {
  const ZenDot(this.color, {super.key, this.size = 8});
  final Color color;
  final double size;

  @override
  Widget build(BuildContext context) => SizedBox.square(
    dimension: size,
    child: DecoratedBox(
      decoration: BoxDecoration(color: color, shape: BoxShape.circle),
    ),
  );
}

class ZenPanel extends StatelessWidget {
  const ZenPanel({
    super.key,
    required this.child,
    this.color = Zen.low,
    this.padding = const EdgeInsets.all(16),
    this.motif,
  });
  final Widget child;
  final Color color;
  final EdgeInsetsGeometry padding;
  final ZenMotif? motif;

  @override
  Widget build(BuildContext context) => ClipRRect(
    borderRadius: BorderRadius.circular(14),
    child: ColoredBox(
      color: color,
      child: CustomPaint(
        painter: motif == null ? null : ZenPainter(motif!),
        child: Padding(padding: padding, child: child),
      ),
    ),
  );
}

class ZenField extends StatelessWidget {
  const ZenField(
    this.label, {
    super.key,
    required this.controller,
    this.hint,
    this.description,
    this.prefix,
    this.mono = false,
    this.onChanged,
    this.onSubmitted,
    this.keyboardType,
  });
  final String label;
  final TextEditingController controller;
  final String? hint;
  final String? description;
  final Widget? prefix;
  final bool mono;
  final ValueChanged<String>? onChanged;
  final ValueChanged<String>? onSubmitted;
  final TextInputType? keyboardType;

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    spacing: 4,
    children: [
      ExcludeSemantics(
        child: Text(label, style: Zen.label.copyWith(color: Zen.muted)),
      ),
      Semantics(
        label: label,
        child: TextField(
          controller: controller,
          onChanged: onChanged,
          onSubmitted: onSubmitted,
          keyboardType: keyboardType,
          style: mono
              ? Zen.body.copyWith(fontFamily: 'Red Hat Mono')
              : Zen.body,
          decoration: InputDecoration(
            hintText: hint,
            prefixIconConstraints: const BoxConstraints(
              minWidth: 36,
              minHeight: 36,
            ),
            prefixIcon: prefix == null
                ? null
                : Center(widthFactor: 1, heightFactor: 1, child: prefix),
            prefixIconColor: Zen.outline,
          ),
        ),
      ),
      if (description != null)
        Text(description!, style: Zen.small.copyWith(color: Zen.success)),
    ],
  );
}

class ZenSwitcher extends StatefulWidget {
  const ZenSwitcher({
    super.key,
    required this.items,
    required this.value,
    required this.onChanged,
  });
  final List<String> items;
  final String value;
  final ValueChanged<String> onChanged;

  @override
  State<ZenSwitcher> createState() => _ZenSwitcherState();
}

class _ZenSwitcherState extends State<ZenSwitcher> {
  final _focus = FocusNode();

  @override
  void dispose() {
    _focus.dispose();
    super.dispose();
  }

  KeyEventResult _move(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final step = switch (event.logicalKey) {
      LogicalKeyboardKey.arrowLeft => -1,
      LogicalKeyboardKey.arrowRight => 1,
      _ => 0,
    };
    if (step == 0) return KeyEventResult.ignored;
    final index = widget.items.indexOf(widget.value);
    final next = (index + step).clamp(0, widget.items.length - 1);
    if (index != next) widget.onChanged(widget.items[next]);
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) => Focus(
    focusNode: _focus,
    onKeyEvent: _move,
    descendantsAreFocusable: false,
    onFocusChange: (_) => setState(() {}),
    child: DecoratedBox(
      decoration: BoxDecoration(
        color: Zen.lowest,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(
          color: _focus.hasFocus ? Zen.primary : Colors.transparent,
          width: 2,
        ),
      ),
      child: SegmentedButton<String>(
        segments: [
          for (final item in widget.items)
            ButtonSegment(value: item, label: Text(item)),
        ],
        selected: {widget.value},
        emptySelectionAllowed: true,
        onSelectionChanged: (items) {
          _focus.requestFocus();
          if (items.isNotEmpty) widget.onChanged(items.single);
        },
        showSelectedIcon: false,
        style: ButtonStyle(
          tapTargetSize: MaterialTapTargetSize.shrinkWrap,
          textStyle: const WidgetStatePropertyAll(Zen.mono),
          side: const WidgetStatePropertyAll(BorderSide.none),
          backgroundColor: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.selected)
                ? Zen.selected
                : Colors.transparent,
          ),
        ),
      ),
    ),
  );
}

class ZenMeter extends StatelessWidget {
  const ZenMeter(this.used, this.total, {super.key});
  final int used;
  final int total;

  @override
  Widget build(BuildContext context) {
    final ratio = total > 0 ? (used / total).clamp(0, 1) : 0;
    final percent = (ratio * 100).round();
    return Semantics(
      label: 'Context usage',
      role: total > 0 ? SemanticsRole.progressBar : null,
      minValue: total > 0 ? '0' : null,
      maxValue: total > 0 ? '100' : null,
      value: total > 0 ? '$percent' : 'Capacity unavailable',
      hint: total > 0 ? '${math.max(used, 0)} of $total tokens' : null,
      excludeSemantics: true,
      child: Row(
        mainAxisSize: MainAxisSize.min,
        spacing: 4,
        children: [
          for (var i = 0; i < 10; i++)
            SizedBox(
              width: 6,
              height: 12,
              child: DecoratedBox(
                decoration: BoxDecoration(
                  color: i < (ratio * 10).round() ? Zen.primary : Zen.highest,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
            ),
          Text(
            total > 0 ? '$percent%' : '—',
            style: Zen.mono.copyWith(color: Zen.muted),
          ),
        ],
      ),
    );
  }
}

class ZenTile extends StatelessWidget {
  const ZenTile(this.size, {super.key, required this.child});
  final double size;
  final Widget child;

  @override
  Widget build(BuildContext context) => SizedBox.square(
    dimension: size,
    child: DecoratedBox(
      decoration: BoxDecoration(
        color: Zen.primaryContainer,
        borderRadius: BorderRadius.circular(size / 4),
      ),
      child: Center(child: child),
    ),
  );
}

class ZenEnso extends StatelessWidget {
  const ZenEnso(this.size, {super.key, this.color = Zen.primary});
  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) => CustomPaint(
    size: Size.square(size),
    painter: ZenPainter(ZenMotif.enso, color),
  );
}

class ZenPainter extends CustomPainter {
  const ZenPainter(this.motif, [this.color = Zen.outline]);
  final ZenMotif motif;
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke;
    switch (motif) {
      case ZenMotif.enso:
        final unit = size.shortestSide / 24;
        final center = size.center(Offset.zero);
        paint.strokeWidth = 1.5 * unit;
        canvas.drawArc(
          Rect.fromCircle(center: center, radius: 9 * unit),
          -math.pi / 2,
          5.05,
          false,
          paint,
        );
        canvas.drawCircle(center, 2.5 * unit, paint);
      case ZenMotif.contours:
        final width = math.min(size.width, 560.0);
        final x = size.width - width;
        final scale = math.min(size.height / 220, 1.0);
        for (var i = 0; i < 3; i++) {
          final y = (65 + i * 32) * scale;
          paint.color = Zen.primary.withValues(alpha: .04 + i * .01);
          canvas.drawPath(
            Path()
              ..moveTo(x, y + 62 * scale)
              ..cubicTo(
                x + width * .18,
                y + 12 * scale,
                x + width * .38,
                y + 103 * scale,
                x + width * .58,
                y + 45 * scale,
              )
              ..cubicTo(
                x + width * .78,
                y - 13 * scale,
                x + width * .89,
                y + 51 * scale,
                size.width,
                y + 13 * scale,
              ),
            paint,
          );
        }
      case ZenMotif.brackets:
        final length = math.min(8.0, size.shortestSide / 2 - 6);
        if (length <= 0) return;
        for (final dx in [1, -1]) {
          for (final dy in [1, -1]) {
            final corner = Offset(
              dx == 1 ? 6 : size.width - 6,
              dy == 1 ? 6 : size.height - 6,
            );
            canvas.drawLine(corner, corner.translate(dx * length, 0), paint);
            canvas.drawLine(corner, corner.translate(0, dy * length), paint);
          }
        }
      case ZenMotif.grip:
        final end = Offset(size.width - 4, size.height - 4);
        for (final length in [5.0, 10.0]) {
          canvas.drawLine(
            end.translate(-length, 0),
            end.translate(0, -length),
            paint,
          );
        }
    }
  }

  @override
  bool shouldRepaint(ZenPainter oldDelegate) =>
      motif != oldDelegate.motif || color != oldDelegate.color;
}
