package net.huanyu.exporter;

import java.util.ArrayList;
import java.util.List;

/** Non-secret configuration snapshot shared with the offline worker. */
final class BackupSettings {
    String version, algorithm, registration = "UNKNOWN";
    int iterations;
    boolean legacyConfirmed;

    boolean verifiedLegacySource() {
        return legacyConfirmed && version.matches("5\\.(?:3\\.2|4\\.0)(?:-b(?:[0-9]+|CUSTOM))?")
                && ("PASSWORD".equals(registration) || "EMAIL".equals(registration))
                && !declares("TWO_FACTOR") && !declares("PLAINTEXT");
    }
    final List<String> legacy = new ArrayList<>();
    String table = "authme", name = "username", realName = "realname", uuid = "";
    String verifier = "password", salt = "", factor = "totp";

    static boolean separateSalt(String mode) {
        return "SALTEDSHA256".equals(mode) || "SALTEDSHA512".equals(mode) || "DOUBLE_SHA512".equals(mode);
    }

    // A prefix selects a declared format. Never infer an algorithm from a digest's size.
    String mode(String encoded) {
        if (encoded.isEmpty() || encoded.length() > 512 || declares("PLAINTEXT")) return "";
        String detected;
        if (encoded.startsWith("$SHA$")) detected = "SHA256";
        else if (encoded.startsWith("$2a$") || encoded.startsWith("$2b$")) detected = "BCRYPT";
        else if (encoded.startsWith("$2y$")) detected = "BCRYPT2Y";
        else if (encoded.startsWith("$argon2i$")) detected = "ARGON2";
        else if (encoded.startsWith("$argon2id$")) detected = "ARGON2ID";
        else if (encoded.startsWith("pbkdf2$")) detected = "PBKDF2BASE64";
        else if (encoded.startsWith("pbkdf2_sha256$")) {
            if (declares("PBKDF2") == declares("PBKDF2DJANGO")) return "";
            detected = declares("PBKDF2") ? "PBKDF2" : "PBKDF2DJANGO";
        } else {
            if (!legacy.isEmpty()) return "";
            // Validate the explicitly configured mode, without guessing a mode from its length.
            switch (algorithm) {
                case "SALTEDSHA256": return encoded.matches("[a-f0-9]{64}") ? algorithm : "";
                case "SALTEDSHA512": case "DOUBLE_SHA512": case "SHA512":
                    return encoded.matches("[a-f0-9]{128}") ? algorithm : "";
                case "SHA1": return encoded.matches("[a-f0-9]{40}") ? algorithm : "";
                case "MD5": case "DOUBLEMD5": return encoded.matches("[a-f0-9]{32}") ? algorithm : "";
                default: return "";
            }
        }
        if (!declares(detected)) return "";
        switch (detected) {
            case "SHA256": return encoded.matches("\\$SHA\\$[a-zA-Z0-9]{1,128}\\$[a-f0-9]{64}") ? detected : "";
            case "BCRYPT": case "BCRYPT2Y":
                return encoded.matches("\\$2[aby]\\$[0-9]{2}\\$[./A-Za-z0-9]{53}") ? detected : "";
            case "ARGON2": case "ARGON2ID":
                return encoded.matches("\\$argon2id?\\$v=19\\$m=[0-9]+,t=[0-9]+,p=[0-9]+\\$[A-Za-z0-9+/]+\\$[A-Za-z0-9+/]+") ? detected : "";
            default:
                return encoded.matches("pbkdf2(?:_sha256)?\\$[0-9]+\\$[^\\s$]{1,180}\\$[A-Za-z0-9+/=]{40,128}") ? detected : "";
        }
    }

    boolean declares(String mode) {
        return mode.equals(algorithm) || legacy.contains(mode);
    }
}
