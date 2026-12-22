import 'dart:io';
import 'dart:math';

import 'package:sqlite3/sqlite3.dart';

const _uidAlphabet = '23456789abcdefghjkmnpqrstuvwxyz';

class LinkedServer {
  const LinkedServer(this.uid, this.baseUrl, this.alias);

  final String uid;
  final String baseUrl;
  final String alias;

  String get label => alias.isEmpty ? baseUrl : alias;
}

class AlreadyLinked implements Exception {}

class LinkedServerStore {
  LinkedServerStore._(this._db);

  final Database _db;
  final _random = Random.secure();

  static LinkedServerStore open() {
    final env = Platform.environment;
    final config = env['XDG_CONFIG_HOME'];
    final home = env['HOME'];
    final String root;
    if (config != null && config.isNotEmpty) {
      root = config;
    } else if (home != null && home.isNotEmpty) {
      root = '$home/.config';
    } else {
      throw StateError('Cannot locate the desktop config directory');
    }
    final directory = '$root/pwk';
    if (!Directory(directory).existsSync()) {
      final result = Process.runSync('mkdir', [
        '-p',
        '-m',
        '700',
        '--',
        directory,
      ]);
      if (result.exitCode != 0) {
        throw FileSystemException(
          'Cannot create desktop config directory',
          directory,
        );
      }
    }
    final db = sqlite3.open('$directory/pwk.db');
    try {
      db.execute('''CREATE TABLE IF NOT EXISTS linked_servers (
        uid TEXT PRIMARY KEY NOT NULL CHECK (length(uid) = 5 AND uid NOT GLOB '*[^$_uidAlphabet]*'),
        base_url TEXT NOT NULL UNIQUE,
        alias TEXT
      )''');
      return LinkedServerStore._(db);
    } catch (_) {
      db.close();
      rethrow;
    }
  }

  List<LinkedServer> list() => [
    for (final row in _db.select(
      'SELECT uid, base_url, alias FROM linked_servers ORDER BY rowid',
    ))
      LinkedServer(
        row['uid'] as String,
        row['base_url'] as String,
        row['alias'] as String? ?? '',
      ),
  ];

  LinkedServer add(String baseUrl, String alias) {
    for (var attempt = 0; attempt < 10; attempt++) {
      final uid = List.generate(
        5,
        (_) => _uidAlphabet[_random.nextInt(_uidAlphabet.length)],
      ).join();
      try {
        _db.execute(
          'INSERT INTO linked_servers (uid, base_url, alias) VALUES (?, ?, NULLIF(?, \'\'))',
          [uid, baseUrl, alias],
        );
        return LinkedServer(uid, baseUrl, alias);
      } on SqliteException catch (error) {
        switch (error.extendedResultCode) {
          case 1555: // SQLITE_CONSTRAINT_PRIMARYKEY
            continue;
          case 2067: // SQLITE_CONSTRAINT_UNIQUE
            throw AlreadyLinked();
          default:
            rethrow;
        }
      }
    }
    throw StateError('Could not generate a unique linked-server ID');
  }

  void close() => _db.close();
}

final _origin = RegExp(
  r'^(https?)://(\[[^\]]+\]|[^\s:/@\[\]?#]+)(?::([0-9]+))?/?$',
  caseSensitive: false,
);
final _dnsLabel = RegExp(r'^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$');

String? linkServerBaseUrl(String text) {
  text = text.trim();
  if (text.contains('?') || text.contains('#')) return null;
  if (!text.contains('://')) text = 'https://$text';
  final match = _origin.firstMatch(text);
  if (match == null || match.end != text.length) return null;
  final scheme = match[1]!.toLowerCase();
  final host = match[2]!;
  final port = match[3];
  if (port != null) {
    final number = int.tryParse(port);
    if (number == null || number < 1 || number > 65535) return null;
  }
  if (host.startsWith('[')) {
    // URI zone identifiers must use %25 for the separator.
    final address = host.substring(1, host.length - 1);
    final zone = address.indexOf('%');
    if (zone != -1 &&
        (!address.startsWith('%25', zone) || zone + 3 == address.length)) {
      return null;
    }
    if (InternetAddress.tryParse(
          zone == -1 ? address : address.substring(0, zone),
        )?.type !=
        InternetAddressType.IPv6) {
      return null;
    }
  } else {
    final dns = host.endsWith('.') ? host.substring(0, host.length - 1) : host;
    if (dns.length > 253 || !dns.split('.').every(_dnsLabel.hasMatch)) {
      return null;
    }
  }
  final base =
      '$scheme://${host.startsWith('[') ? host : host.toLowerCase()}${port == null ? '' : ':$port'}';
  return Uri.tryParse(base) == null ? null : base;
}

class ServerPing {
  final _client = HttpClient();
  bool _cancelled = false;

  Future<bool> check(String baseUrl) async {
    if (_cancelled) return false;
    try {
      return await _check(baseUrl).timeout(const Duration(seconds: 5));
    } on Exception {
      return false;
    } finally {
      cancel();
    }
  }

  Future<bool> _check(String baseUrl) async {
    final request = await _client.getUrl(Uri.parse('$baseUrl/api/v3/ping'));
    // A connection can finish opening after HttpClient.close(force: true).
    if (_cancelled) {
      request.done.ignore();
      request.abort();
      return false;
    }
    request.followRedirects = false;
    final response = await request.close();
    return !_cancelled && response.statusCode == HttpStatus.ok;
  }

  void cancel() {
    if (_cancelled) return;
    _cancelled = true;
    _client.close(force: true);
  }
}
