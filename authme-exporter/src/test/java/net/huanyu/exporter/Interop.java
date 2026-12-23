package net.huanyu.exporter;

import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.sql.Connection;
import java.sql.DriverManager;
import java.sql.PreparedStatement;
import java.sql.Statement;
import java.util.Arrays;
import java.util.Locale;

/** Synthetic cross-language fixture only; this class and its test vectors are not packaged. */
public final class Interop {
    private static final String SHA = "$SHA$0123456789abcdef$d1e3a7e9bff26eb0c16addf843e4f4bcff82e86ebcdfad4effc79f32ceaf9a4d";
    private static final String BCRYPT = "$2a$10$tPuV5qqoTk6n9oca9m4Dm.KUCZhZOZx7gBvE6e6Rf6FYirIEWsotS";

    private static void insert(PreparedStatement stmt, String name, String uuid, String verifier, String factor) throws Exception {
        stmt.setString(1, name.toLowerCase(Locale.ROOT));
        stmt.setString(2, name.equals("Missing") ? "" : name);
        stmt.setString(3, uuid);
        stmt.setString(4, verifier);
        stmt.setString(5, factor);
        stmt.executeUpdate();
    }

    public static void main(String[] args) throws Exception {
        Path dir = Paths.get(args[0]);
        Path offline = Files.createDirectories(dir.resolve("offline"));
        Path source = Files.createTempFile(offline, "synthetic-", ".db");
        BackupSettings settings = new BackupSettings();
        settings.version = "5.3.2-b1729";
        settings.registration = "PASSWORD";
        if (settings.verifiedLegacySource()) throw new AssertionError("missing confirmation");
        settings.legacyConfirmed = true;
        if (!settings.verifiedLegacySource()) throw new AssertionError("release build number");
        settings.version = "5.4.0-bCUSTOM";
        settings.registration = "EMAIL";
        if (!settings.verifiedLegacySource()) throw new AssertionError("email registration");
        settings.legacy.add("TWO_FACTOR");
        if (settings.verifiedLegacySource()) throw new AssertionError("second factor");
        settings.legacy.clear();
        settings.version = "5.6.0";
        if (settings.verifiedLegacySource()) throw new AssertionError("modern override");
        settings.legacyConfirmed = false;
        settings.algorithm = "SHA256";
        settings.legacy.addAll(Arrays.asList("BCRYPT", "MD5"));
        settings.iterations = 10000;
        settings.uuid = "profile_id";
        MigrationPackage pack = new MigrationPackage(dir, settings);
        try {
            Class.forName("org.sqlite.JDBC");
            try (Connection db = DriverManager.getConnection("jdbc:sqlite:" + source); Statement query = db.createStatement()) {
                db.setAutoCommit(false);
                query.execute("CREATE TABLE authme(username TEXT,realname TEXT,profile_id TEXT,password TEXT,totp TEXT)");
                try (PreparedStatement stmt = db.prepareStatement("INSERT INTO authme VALUES(?,?,?,?,?)")) {
                    insert(stmt, "Steve", "", SHA, null);
                    insert(stmt, "Alex", "99dfe245-d8fb-4eba-8963-cd994274a901", BCRYPT, "");
                    insert(stmt, "Missing", "", SHA, "");
                    insert(stmt, "NoVerifier", "", "", "");
                    insert(stmt, "TwoFactor", "", SHA, "synthetic-present");
                    for (int i=0; i<502; i++) insert(stmt, "Test" + i, "", SHA, "");
                }
                db.commit();
            }
            String file = source.getFileName().toString();
            try {
                OfflineBackup.read(dir, "../" + file, settings, pack);
                throw new AssertionError("path traversal");
            } catch (OfflineBackup.InvalidInput expected) { }
            Path journal = Files.createFile(offline.resolve(file + "-wal"));
            try {
                OfflineBackup.read(dir, file, settings, pack);
                throw new AssertionError("incomplete backup");
            } catch (OfflineBackup.InvalidInput expected) { }
            Files.delete(journal);
            OfflineBackup.read(dir, file, settings, pack);
            pack.add("unchecked", "Unchecked", "", "unknown", "", "", "");
            if (pack.count()!=508) throw new AssertionError("row count");
            pack.finish(dir);
        } finally {
            Files.deleteIfExists(source);
        }
    }
}
