package net.huanyu.exporter;

import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;
import java.util.UUID;

/** Synthetic cross-language fixture only; this class and its test vectors are not packaged. */
public final class Interop {
    private static final String SHA = "$SHA$0123456789abcdef$d1e3a7e9bff26eb0c16addf843e4f4bcff82e86ebcdfad4effc79f32ceaf9a4d";
    private static final String BCRYPT = "$2a$10$tPuV5qqoTk6n9oca9m4Dm.KUCZhZOZx7gBvE6e6Rf6FYirIEWsotS";

    public static final class FakeHashedPassword {
        private final String hash;
        private final String salt;

        FakeHashedPassword(String hash, String salt) {
            this.hash = hash;
            this.salt = salt;
        }

        public String getHash() { return hash; }
        public String getSalt() { return salt; }
    }

    public static final class FakePlayerAuth {
        private final String nickname;
        private final String realName;
        private final UUID uuid;
        private final FakeHashedPassword password;
        private final String totpKey;

        FakePlayerAuth(String name, UUID uuid, String verifier, String factor) {
            this.nickname = name.toLowerCase(Locale.ROOT);
            this.realName = name.equals("Missing") ? "" : name;
            this.uuid = uuid;
            this.password = new FakeHashedPassword(verifier, "");
            this.totpKey = factor;
        }

        public String getNickname() { return nickname; }
        public String getRealName() { return realName; }
        public UUID getUuid() { return uuid; }
        public FakeHashedPassword getPassword() { return password; }
        public String getTotpKey() { return totpKey; }
    }

    public static final class FakeDataSource {
        private final List<FakePlayerAuth> rows;

        FakeDataSource(List<FakePlayerAuth> rows) {
            this.rows = rows;
        }

        public List<FakePlayerAuth> getAllAuths() {
            return rows;
        }
    }

    public static void main(String[] args) throws Exception {
        Path dir = Paths.get(args[0]);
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
        settings.version = "6.1.0-b2795";
        if (settings.verifiedLegacySource()) throw new AssertionError("modern override");
        settings.legacyConfirmed = false;
        settings.algorithm = "SHA256";
        settings.legacy.addAll(Arrays.asList("BCRYPT", "MD5"));
        settings.iterations = 10000;

        List<FakePlayerAuth> rows = new ArrayList<>();
        rows.add(new FakePlayerAuth("Steve", null, SHA, null));
        rows.add(new FakePlayerAuth("Alex", UUID.fromString("99dfe245-d8fb-4eba-8963-cd994274a901"), BCRYPT, ""));
        rows.add(new FakePlayerAuth("Missing", null, SHA, ""));
        rows.add(new FakePlayerAuth("NoVerifier", null, "", ""));
        rows.add(new FakePlayerAuth("TwoFactor", null, SHA, "synthetic-present"));
        // Distinct Unicode names and storage-collation neighbors for the importer.
        for (String name : Arrays.asList("小明", "星河Ab", "Test2", "José", "Jose", "全Ａ", "全A")) {
            rows.add(new FakePlayerAuth(name, null, SHA, ""));
        }
        rows.add(new FakePlayerAuth("长名123456789012345678901234567890", null, SHA, ""));
        for (int i = 6; i < 502; i++) {
            rows.add(new FakePlayerAuth("Test" + i, null, SHA, ""));
        }

        MigrationPackage pack = new MigrationPackage(dir, settings);
        try {
            AuthMeReflect.read(new Object(), settings, pack);
            throw new AssertionError("invalid datasource accepted");
        } catch (AuthMeReflect.InvalidData expected) { }

        AuthMeReflect.read(new FakeDataSource(rows), settings, pack);
        pack.add("unchecked", "Unchecked", "", "unknown", "", "", "");
        if (pack.count() != 510) throw new AssertionError("row count");
        pack.finish(dir);
    }
}
