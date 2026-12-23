package net.huanyu.exporter;

import org.sqlite.SQLiteConfig;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.attribute.BasicFileAttributes;
import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.Statement;
import java.util.HashSet;
import java.util.Locale;
import java.util.Set;
import java.util.regex.Pattern;

/** A single operator-supplied, standalone backup. No live DB connection, auto-discovery or writable fallback. */
final class OfflineBackup {
    static final class InvalidInput extends IOException { }
    private static final Pattern FILE = Pattern.compile("[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,100}\\.(?:db|sqlite|sqlite3)", Pattern.CASE_INSENSITIVE);
    private static final Pattern IDENTIFIER = Pattern.compile("[a-zA-Z_][a-zA-Z0-9_]{0,63}");

    private static Path backup(Path directory, String file) throws Exception {
        if (!FILE.matcher(file).matches()) throw new InvalidInput();
        Path folder = directory.resolve("offline");
        Path path = folder.resolve(file);
        if (!Files.isDirectory(folder, LinkOption.NOFOLLOW_LINKS) || !Files.isRegularFile(path, LinkOption.NOFOLLOW_LINKS)
                || !path.toRealPath().getParent().equals(directory.toRealPath().resolve("offline"))) throw new InvalidInput();
        for (String suffix : new String[]{"-wal", "-shm", "-journal"}) {
            if (!Files.notExists(folder.resolve(file + suffix), LinkOption.NOFOLLOW_LINKS)) throw new InvalidInput();
        }
        if (Files.getFileStore(path).supportsFileAttributeView("unix")
                && !Integer.valueOf(1).equals(Files.getAttribute(path, "unix:nlink"))) throw new InvalidInput();
        return path;
    }

    private static String id(String identifier) throws InvalidInput {
        if (!IDENTIFIER.matcher(identifier).matches()) throw new InvalidInput();
        return "\"" + identifier + "\"";
    }

    private static String column(Set<String> columns, String name, boolean required) throws InvalidInput {
        if (!name.isEmpty() && columns.contains(name.toLowerCase(Locale.ROOT))) return id(name);
        if (required) throw new InvalidInput();
        return "NULL";
    }

    private static Set<String> columns(Connection db, String table) throws Exception {
        try (PreparedStatement q = db.prepareStatement("SELECT 1 FROM sqlite_master WHERE type='table' AND name=? COLLATE NOCASE AND upper(ltrim(sql)) LIKE 'CREATE TABLE %'")) {
            q.setString(1, table);
            try (ResultSet r = q.executeQuery()) {
                if (!r.next()) throw new InvalidInput();
            }
        }
        Set<String> columns = new HashSet<>();
        try (Statement q = db.createStatement(); ResultSet r = q.executeQuery("PRAGMA table_info(" + id(table) + ")")) {
            while (r.next()) columns.add(r.getString("name").toLowerCase(Locale.ROOT));
        }
        return columns;
    }

    private static String select(Connection db, BackupSettings s) throws Exception {
        Set<String> cols = columns(db, s.table);
        String factor = column(cols, s.factor, false);
        // Only the presence of a second factor may leave SQLite. Never select its key.
        String factorState = "NULL".equals(factor) ? "'unknown'" : "CASE WHEN " + factor
                + " IS NULL OR length(" + factor + ")=0 THEN 'none' ELSE 'required' END";
        return "SELECT " + column(cols, s.name, true) + "," + column(cols, s.realName, false) + ","
                + column(cols, s.uuid, !s.uuid.isEmpty()) + "," + column(cols, s.verifier, true) + ","
                + column(cols, s.salt, false) + "," + factorState + " FROM " + id(s.table);
    }

    private static String value(ResultSet rs, int index, int limit) throws Exception {
        String result = rs.getString(index);
        if (result == null) return "";
        if (result.length() > limit) throw new InvalidInput();
        return result;
    }

    static void read(Path directory, String file, BackupSettings settings, MigrationPackage pack) throws Exception {
        Path path = backup(directory, file);
        BasicFileAttributes before = Files.readAttributes(path, BasicFileAttributes.class);
        SQLiteConfig config = new SQLiteConfig();
        config.setReadOnly(true);
        config.enableLoadExtension(false);
        String url = "jdbc:sqlite:" + path.toUri().toASCIIString() + "?mode=ro&immutable=1";
        try (Connection db = config.createConnection(url); Statement query = db.createStatement()) {
            if (!db.isReadOnly()) throw new InvalidInput();
            query.execute("PRAGMA query_only=ON");
            query.execute("PRAGMA trusted_schema=OFF");
            try (ResultSet r = query.executeQuery(select(db, settings))) {
                while (r.next()) {
                    if (Thread.currentThread().isInterrupted()) throw new InterruptedException();
                    String factor = value(r, 6, 10);
                    boolean legacy = "unknown".equals(factor) && settings.verifiedLegacySource();
                    if ((settings.declares("TWO_FACTOR") || "TWO_FACTOR".equals(settings.registration))
                            && "none".equals(factor)) factor = "unknown";
                    String verifier = "none".equals(factor) || legacy ? value(r, 4, 1024) : "";
                    String mode = settings.mode(verifier);
                    if (legacy && !mode.isEmpty() && verifier.contains("$")) factor = "none";
                    String salt = BackupSettings.separateSalt(mode) ? value(r, 5, 128) : "";
                    if (BackupSettings.separateSalt(mode) && salt.isEmpty()) mode = "";
                    pack.add(value(r, 1, 128), value(r, 2, 128), value(r, 3, 36), factor, mode, verifier, salt);
                }
            }
        }
        BasicFileAttributes after = Files.readAttributes(backup(directory, file), BasicFileAttributes.class);
        if (before.size() != after.size() || !before.lastModifiedTime().equals(after.lastModifiedTime())
                || !java.util.Objects.equals(before.fileKey(), after.fileKey())) throw new InvalidInput();
    }
}
