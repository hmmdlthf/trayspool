import 'package:flutter_test/flutter_test.dart';
import 'package:trayspool/args.dart';
import 'package:trayspool/paths.dart';

void main() {
  group('parseArgs', () {
    test('no arguments: shown, default folders, not after an update', () {
      final a = parseArgs([]);
      expect(a.background, isFalse);
      expect(a.dataDir, isNull);
      expect(a.afterUpdate, isFalse);
    });

    test('--background and --after-update', () {
      final a = parseArgs(['--background', '--after-update']);
      expect(a.background, isTrue);
      expect(a.afterUpdate, isTrue);
    });

    test('--data-dir takes the next argument or =value', () {
      expect(parseArgs(['--data-dir', '/tmp/ts']).dataDir, '/tmp/ts');
      expect(parseArgs(['--data-dir=/tmp/ts2']).dataDir, '/tmp/ts2');
      expect(
        parseArgs(['--data-dir', '/tmp/ts', '--background']).background,
        isTrue,
      );
    });

    test('--data-dir without a folder is an error', () {
      expect(() => parseArgs(['--data-dir']), throwsFormatException);
      expect(() => parseArgs(['--data-dir=']), throwsFormatException);
      expect(
        () => parseArgs(['--data-dir', '--background']),
        throwsFormatException,
      );
    });

    test('unknown arguments are ignored', () {
      final a = parseArgs(['--something', 'else']);
      expect(a.background, isFalse);
      expect(a.dataDir, isNull);
    });
  });

  group('defaultPaths', () {
    test('Windows: per-user folders under LOCALAPPDATA', () {
      final p = defaultPaths(
        windows: true,
        environment: {'LOCALAPPDATA': r'C:\Users\amy\AppData\Local'},
      );
      expect(p.dataDir, r'C:\Users\amy\AppData\Local\TraySpool\data');
      expect(p.tlsDir, r'C:\Users\amy\AppData\Local\TraySpool\tls');
      expect(p.webviewDir, r'C:\Users\amy\AppData\Local\TraySpool\webview');
      expect(p.installRoot, r'C:\Users\amy\AppData\Local\Programs\TraySpool');
    });

    test('Windows: USERPROFILE when LOCALAPPDATA is not set', () {
      final p = defaultPaths(
        windows: true,
        environment: {'USERPROFILE': r'C:\Users\amy'},
      );
      expect(p.dataDir, r'C:\Users\amy\AppData\Local\TraySpool\data');
    });

    test('no AppData or home folder is a clear error', () {
      expect(
        () => defaultPaths(windows: true, environment: {}),
        throwsA(
          isA<StateError>().having(
            (e) => e.message,
            'message',
            contains("can't find this user's AppData folder"),
          ),
        ),
      );
      expect(
        () => defaultPaths(windows: false, environment: {}),
        throwsStateError,
      );
    });

    test('Linux: under ~/.local/share/trayspool', () {
      final p = defaultPaths(
        windows: false,
        environment: {'HOME': '/home/amy'},
      );
      expect(p.dataDir, '/home/amy/.local/share/trayspool/data');
      expect(p.tlsDir, '/home/amy/.local/share/trayspool/tls');
      expect(p.webviewDir, '/home/amy/.local/share/trayspool/webview');
      expect(p.installRoot, isNull);
    });

    test('--data-dir puts every folder under it', () {
      final p = AppPaths.under('/tmp/ts', windows: false);
      expect(p.dataDir, '/tmp/ts/data');
      expect(p.tlsDir, '/tmp/ts/tls');
      expect(p.webviewDir, '/tmp/ts/webview');
      expect(p.installRoot, isNull);
    });
  });
}
