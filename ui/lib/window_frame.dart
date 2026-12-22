import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import 'graphite_zen.dart';

class WindowFrame extends StatelessWidget {
  const WindowFrame({super.key, required this.child, this.badge, this.action});
  final Widget child;
  final Widget? badge;
  final Widget? action;

  static const _window = MethodChannel('pwk/window');
  static void _command(String method) =>
      unawaited(_window.invokeMethod<void>(method));
  static void _onPress(PointerDownEvent event, String method) {
    if (event.buttons == kPrimaryMouseButton) _command(method);
  }

  @override
  Widget build(BuildContext context) => Stack(
    children: [
      Column(
        children: [
          SizedBox(
            height: 56,
            child: ColoredBox(
              color: Zen.low,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16),
                child: Row(
                  spacing: 8,
                  children: [
                    Expanded(
                      child: Listener(
                        behavior: HitTestBehavior.opaque,
                        onPointerDown: (event) => _onPress(event, 'drag'),
                        child: Row(
                          spacing: 8,
                          children: [
                            const ZenEnso(20),
                            const Text('PWK', style: Zen.mono),
                            if (badge != null) Flexible(child: badge!),
                          ],
                        ),
                      ),
                    ),
                    ?action,
                    ZenButton(
                      'Close window',
                      height: 36,
                      icon: Icons.close,
                      iconOnly: true,
                      onPressed: () => _command('close'),
                    ),
                  ],
                ),
              ),
            ),
          ),
          Expanded(
            child: SizedBox.expand(
              child: CustomPaint(
                painter: const ZenPainter(ZenMotif.contours),
                child: child,
              ),
            ),
          ),
        ],
      ),
      Positioned(
        right: 0,
        bottom: 0,
        child: MouseRegion(
          cursor: SystemMouseCursors.resizeDownRight,
          child: Listener(
            behavior: HitTestBehavior.opaque,
            onPointerDown: (event) => _onPress(event, 'resize'),
            child: const CustomPaint(
              size: Size.square(20),
              painter: ZenPainter(ZenMotif.grip),
            ),
          ),
        ),
      ),
    ],
  );
}
