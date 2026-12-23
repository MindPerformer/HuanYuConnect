package net.huanyu.exporter;

import com.nimbusds.jose.jwk.Curve;
import com.nimbusds.jose.jwk.ECKey;
import com.nimbusds.jose.jwk.gen.ECKeyGenerator;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.attribute.AclEntry;
import java.nio.file.attribute.AclEntryPermission;
import java.nio.file.attribute.AclEntryType;
import java.nio.file.attribute.AclFileAttributeView;
import java.nio.file.attribute.PosixFileAttributeView;
import java.nio.file.attribute.PosixFilePermissions;
import java.security.KeyPair;
import java.util.Collections;
import java.util.EnumSet;

/** The origin signing key never leaves the server; only its public key is included in the package. */
final class SourceKey {
    private static void restrict(Path path) throws IOException {
        if (Files.getFileAttributeView(path, PosixFileAttributeView.class) != null) {
            Files.setPosixFilePermissions(path, PosixFilePermissions.fromString("rw-------"));
            return;
        }
        AclFileAttributeView acl = Files.getFileAttributeView(path, AclFileAttributeView.class);
        if (acl == null) throw new IOException("Owner-only storage unavailable");
        AclEntry owner = AclEntry.newBuilder().setType(AclEntryType.ALLOW).setPrincipal(acl.getOwner())
                .setPermissions(EnumSet.allOf(AclEntryPermission.class)).build();
        acl.setAcl(Collections.singletonList(owner));
    }

    static KeyPair load(Path directory) throws Exception {
        Path path = directory.resolve("source.jwk");
        if (Files.notExists(path, LinkOption.NOFOLLOW_LINKS)) {
            Path tmp = Files.createTempFile(directory, ".origin-", ".part");
            try {
                restrict(tmp);
                ECKey key = new ECKeyGenerator(Curve.P_256).generate();
                Files.write(tmp, key.toJSONString().getBytes(StandardCharsets.UTF_8));
                Files.move(tmp, path);
            } finally {
                Files.deleteIfExists(tmp);
            }
        }
        if (!Files.isRegularFile(path, LinkOption.NOFOLLOW_LINKS) || Files.size(path) > 2048) {
            throw new IOException("Invalid origin key file");
        }
        restrict(path);
        ECKey key = ECKey.parse(new String(Files.readAllBytes(path), StandardCharsets.UTF_8));
        if (!key.isPrivate() || !Curve.P_256.equals(key.getCurve())) throw new IOException("Invalid origin key");
        return key.toKeyPair();
    }
}
