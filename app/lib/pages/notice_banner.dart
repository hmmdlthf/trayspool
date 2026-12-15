/// A coloured card with an icon, one sentence and an optional action, at the top of a page.
library;

import 'package:material_ui/material_ui.dart';

class NoticeBanner extends StatelessWidget {
  const NoticeBanner({
    super.key,
    required this.text,
    required this.color,
    required this.icon,
    this.action,
  });

  /// An error banner with "Try again" calling [onRetry].
  factory NoticeBanner.error(
    BuildContext context,
    String text, {
    VoidCallback? onRetry,
  }) => NoticeBanner(
    text: text,
    color: Theme.of(context).colorScheme.errorContainer,
    icon: Icons.error_outline,
    action: onRetry == null
        ? null
        : TextButton(onPressed: onRetry, child: const Text('Try again')),
  );

  final String text;
  final Color color;
  final IconData icon;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    return Card(
      color: color,
      margin: const EdgeInsets.only(bottom: 16),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Row(
          children: [
            Icon(icon),
            const SizedBox(width: 12),
            Expanded(child: Text(text)),
            ?action,
          ],
        ),
      ),
    );
  }
}
