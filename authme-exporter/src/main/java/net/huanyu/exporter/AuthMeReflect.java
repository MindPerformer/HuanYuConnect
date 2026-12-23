package net.huanyu.exporter;

import org.bukkit.plugin.Plugin;

import java.io.IOException;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Collection;
import java.util.UUID;

/** Read-only reflection adapter for AuthMe's live DataSource and PlayerAuth model. */
final class AuthMeReflect {
    static final class InvalidData extends IOException { }

    private static final String DATASOURCE_TYPE = "fr.xephi.authme.datasource.DataSource";

    private AuthMeReflect() { }

    /** Locate AuthMe's DataSource instance without compile-time coupling to AuthMe. */
    static Object findDataSource(Plugin authme) throws Exception {
        if (authme == null || !authme.isEnabled()) throw new InvalidData();
        Class<?> type = authme.getClass();
        for (Class<?> c = type; c != null && c != Object.class; c = c.getSuperclass()) {
            for (Method method : c.getDeclaredMethods()) {
                if (method.getParameterCount() != 0 || method.getReturnType() == Void.TYPE) continue;
                if (isDataSourceType(method.getReturnType())) {
                    method.setAccessible(true);
                    Object value = method.invoke(authme);
                    if (value != null && hasGetAllAuths(value.getClass())) return value;
                }
            }
        }
        // Prefer canonical field names before scanning all fields by type.
        for (String name : new String[]{"database", "dataSource", "ds"}) {
            Object value = readField(authme, name);
            if (value != null && hasGetAllAuths(value.getClass())) return value;
        }
        for (Class<?> c = type; c != null && c != Object.class; c = c.getSuperclass()) {
            for (Field field : c.getDeclaredFields()) {
                if (!isDataSourceType(field.getType())) continue;
                field.setAccessible(true);
                Object value = field.get(authme);
                if (value != null && hasGetAllAuths(value.getClass())) return value;
            }
        }
        throw new InvalidData();
    }

    private static Object readField(Object target, String name) {
        for (Class<?> c = target.getClass(); c != null && c != Object.class; c = c.getSuperclass()) {
            try {
                Field field = c.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(target);
            } catch (NoSuchFieldException ignored) {
                // Keep searching superclasses.
            } catch (ReflectiveOperationException ignored) {
                return null;
            }
        }
        return null;
    }

    private static boolean isDataSourceType(Class<?> type) {
        if (type == null || type.isPrimitive() || type == Object.class) return false;
        if (DATASOURCE_TYPE.equals(type.getName())) return true;
        for (Class<?> iface : type.getInterfaces()) {
            if (isDataSourceType(iface)) return true;
        }
        return isDataSourceType(type.getSuperclass());
    }

    private static boolean hasGetAllAuths(Class<?> type) {
        return findNoArgMethod(type, "getAllAuths") != null;
    }

    private static Method findNoArgMethod(Class<?> type, String name) {
        try {
            return type.getMethod(name);
        } catch (NoSuchMethodException ignored) {
            for (Class<?> c = type; c != null && c != Object.class; c = c.getSuperclass()) {
                try {
                    Method m = c.getDeclaredMethod(name);
                    if (m.getParameterCount() == 0) {
                        m.setAccessible(true);
                        return m;
                    }
                } catch (NoSuchMethodException next) {
                    // Continue upward.
                }
            }
            return null;
        }
    }

    private static String bounded(Object value, int limit) throws InvalidData {
        if (value == null) return "";
        String text = value.toString();
        if (text.length() > limit) throw new InvalidData();
        return text;
    }

    /** Export all PlayerAuth records from AuthMe's DataSource into the sealed package. */
    static void read(Object dataSource, BackupSettings settings, MigrationPackage pack) throws Exception {
        if (dataSource == null) throw new InvalidData();
        Method getAllAuths = findNoArgMethod(dataSource.getClass(), "getAllAuths");
        if (getAllAuths == null) throw new InvalidData();
        Object raw = getAllAuths.invoke(dataSource);
        if (!(raw instanceof Iterable<?>)) throw new InvalidData();

        Class<?> authClass = null;
        Method getNickname = null, getRealName = null, getUuid = null, getPassword = null, getTotpKey = null;
        Class<?> passwordClass = null;
        Method getHash = null, getSalt = null;

        Iterable<?> rows = raw instanceof Collection<?> ? (Collection<?>) raw : (Iterable<?>) raw;
        for (Object auth : rows) {
            if (Thread.currentThread().isInterrupted()) throw new InterruptedException();
            if (auth == null) continue;
            if (auth.getClass() != authClass) {
                authClass = auth.getClass();
                getNickname = findNoArgMethod(authClass, "getNickname");
                getRealName = findNoArgMethod(authClass, "getRealName");
                getUuid = findNoArgMethod(authClass, "getUuid");
                getPassword = findNoArgMethod(authClass, "getPassword");
                getTotpKey = findNoArgMethod(authClass, "getTotpKey");
                if (getNickname == null || getPassword == null) throw new InvalidData();
            }

            String name = bounded(getNickname.invoke(auth), 128);
            String realName = getRealName != null ? bounded(getRealName.invoke(auth), 128) : "";
            String uuid = "";
            if (getUuid != null) {
                Object rawUuid = getUuid.invoke(auth);
                if (rawUuid instanceof UUID) {
                    uuid = rawUuid.toString();
                } else if (rawUuid != null) {
                    uuid = bounded(rawUuid, 36);
                }
            }

            // Only the presence of a second factor may leave AuthMe. Never retain or export the secret key.
            String factor;
            if (getTotpKey == null) {
                factor = "unknown";
            } else {
                Object totp = getTotpKey.invoke(auth);
                factor = (totp == null || totp.toString().isEmpty()) ? "none" : "required";
            }
            boolean legacy = "unknown".equals(factor) && settings.verifiedLegacySource();
            if ((settings.declares("TWO_FACTOR") || "TWO_FACTOR".equals(settings.registration))
                    && "none".equals(factor)) {
                factor = "unknown";
            }

            String hash = "";
            String rawSalt = "";
            if ("none".equals(factor) || legacy) {
                Object password = getPassword.invoke(auth);
                if (password instanceof String) {
                    hash = bounded(password, 1024);
                } else if (password != null) {
                    if (password.getClass() != passwordClass) {
                        passwordClass = password.getClass();
                        getHash = findNoArgMethod(passwordClass, "getHash");
                        getSalt = findNoArgMethod(passwordClass, "getSalt");
                        if (getHash == null) throw new InvalidData();
                    }
                    hash = bounded(getHash.invoke(password), 1024);
                    if (getSalt != null) rawSalt = bounded(getSalt.invoke(password), 128);
                }
            }

            String mode = settings.mode(hash);
            if (legacy && !mode.isEmpty() && hash.contains("$")) factor = "none";
            String salt = BackupSettings.separateSalt(mode) ? rawSalt : "";
            if (BackupSettings.separateSalt(mode) && salt.isEmpty()) mode = "";
            pack.add(name, realName, uuid, factor, mode, hash, salt);
        }
    }
}
