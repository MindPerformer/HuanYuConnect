package net.huanyu.exporter;

import com.google.gson.Gson;
import com.nimbusds.jose.EncryptionMethod;
import com.nimbusds.jose.JWEAlgorithm;
import com.nimbusds.jose.JWEHeader;
import com.nimbusds.jose.JWEObject;
import com.nimbusds.jose.Payload;
import com.nimbusds.jose.crypto.RSAEncrypter;

import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.Signature;
import java.security.interfaces.RSAPublicKey;
import java.security.spec.X509EncodedKeySpec;
import java.time.Instant;
import java.util.Base64;
import java.util.List;
import java.util.UUID;

/** HYC/2: signed LF-delimited UTF-8 records sealed to exactly one destination. */
final class MigrationPackage {
    private static final Gson JSON = new Gson();
    private static final int MAX_ROWS = 200000;
    private static final int MAX_PACKAGE = 31 * 1024 * 1024;

    private static final class Target {
        int format;
        String batch, expiresAt, publicKey;
    }
    private static final class Manifest {
        final int format = 2;
        String sourceKey, batch, source, version, algorithm;
        List<String> legacy;
        int iterations;
    }
    private static final class Identity {
        String name, realName, uuid, secondFactor;
        Credential credential;
    }
    private static final class Credential {
        String algorithm = "", hash = "", salt = "";
    }

    private final Target target;
    private final RSAPublicKey recipient;
    private final KeyPair origin;
    private final Signature signature;
    private final ByteArrayOutputStream payload = new ByteArrayOutputStream();
    private int count;

    MigrationPackage(Path directory, BackupSettings settings) throws Exception {
        Path config = directory.resolve("target.json");
        if (!Files.isRegularFile(config, LinkOption.NOFOLLOW_LINKS) || Files.size(config) > 8192) {
            throw new IllegalArgumentException();
        }
        try (BufferedReader file = Files.newBufferedReader(config, StandardCharsets.UTF_8)) {
            target = JSON.fromJson(file, Target.class);
        }
        if (target.format != 2 || !target.batch.matches("[a-f0-9]{32}")
                || !Instant.parse(target.expiresAt).isAfter(Instant.now())) throw new IllegalArgumentException();
        X509EncodedKeySpec spec = new X509EncodedKeySpec(Base64.getDecoder().decode(target.publicKey));
        recipient = (RSAPublicKey) KeyFactory.getInstance("RSA").generatePublic(spec);
        if (recipient.getModulus().bitLength() < 3072) throw new IllegalArgumentException();
        Path source = directory.resolve("source.id");
        if (Files.notExists(source)) {
            Files.write(source, UUID.randomUUID().toString().getBytes(StandardCharsets.US_ASCII), StandardOpenOption.CREATE_NEW);
        }
        if (!Files.isRegularFile(source, LinkOption.NOFOLLOW_LINKS) || Files.size(source) > 64) throw new IllegalArgumentException();
        Manifest header = new Manifest();
        header.source = UUID.fromString(new String(Files.readAllBytes(source), StandardCharsets.US_ASCII).trim()).toString();
        header.batch = target.batch;
        origin = SourceKey.load(directory);
        header.sourceKey = Base64.getEncoder().encodeToString(origin.getPublic().getEncoded());
        header.version = settings.version;
        header.algorithm = settings.algorithm;
        header.legacy = settings.legacy;
        header.iterations = settings.iterations;
        signature = Signature.getInstance("SHA256withECDSA");
        signature.initSign(origin.getPrivate());
        append(header);
    }

    private void append(Object value) throws Exception {
        byte[] line = (JSON.toJson(value) + "\n").getBytes(StandardCharsets.UTF_8);
        if (line.length > 8192 || line.length + payload.size() > MAX_PACKAGE * 3 / 4) throw new IllegalArgumentException();
        signature.update(line);
        payload.write(line);
    }

    void add(String name, String realName, String uuid, String factor, String mode, String verifier, String salt) throws Exception {
        if (++count > MAX_ROWS) throw new IllegalArgumentException();
        Identity row = new Identity();
        row.name = name;
        row.realName = realName;
        row.uuid = uuid;
        row.secondFactor = factor;
        row.credential = new Credential();
        if ("none".equals(factor) && !mode.isEmpty()) {
            row.credential.algorithm = mode;
            row.credential.hash = verifier;
            row.credential.salt = salt;
        }
        append(row);
    }

    int count() { return count; }

    Path finish(Path directory) throws Exception {
        if (count == 0 || !Instant.parse(target.expiresAt).isAfter(Instant.now())) throw new IllegalStateException();
        String trailer = "{\"complete\":" + count + ",\"signature\":\"" + Base64.getEncoder().encodeToString(signature.sign()) + "\"}\n";
        payload.write(trailer.getBytes(StandardCharsets.US_ASCII));
        JWEObject jwe = new JWEObject(new JWEHeader(JWEAlgorithm.RSA_OAEP_256, EncryptionMethod.A256GCM),
                new Payload(payload.toByteArray()));
        jwe.encrypt(new RSAEncrypter(recipient));
        byte[] encrypted = jwe.serialize().getBytes(StandardCharsets.US_ASCII);
        if (encrypted.length > MAX_PACKAGE) throw new IllegalArgumentException();
        Path out = directory.resolve(target.batch + ".hyc");
        Path tmp = Files.createTempFile(directory, "export-", ".part");
        try {
            Files.write(tmp, encrypted);
            return Files.move(tmp, out, StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
        } finally {
            Files.deleteIfExists(tmp);
        }
    }
}
