package net.huanyu.exporter;

import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Properties;

final class Messages {
    private final Map<String, Properties> languages = new HashMap<>();
    private final String server;

    Messages(String language) {
        server = resolve(language, "zh-CN");
        for (String id : new String[]{"zh-CN", "zh-TW", "en"}) {
            String path = "/lang/" + id + ".properties";
            Properties entries = new Properties();
            try (InputStream file = Messages.class.getResourceAsStream(path)) {
                if (file == null) throw new IllegalStateException(path);
                entries.load(new InputStreamReader(file, StandardCharsets.UTF_8));
            } catch (IOException e) {
                throw new IllegalStateException(path, e);
            }
            languages.put(id, entries);
        }
    }

    private static String resolve(String tag, String fallback) {
        if (tag == null) return fallback;
        Locale locale = Locale.forLanguageTag(tag.replace('_', '-'));
        if ("en".equals(locale.getLanguage())) return "en";
        if (!"zh".equals(locale.getLanguage())) return fallback;
        if ("Hant".equals(locale.getScript())) return "zh-TW";
        if ("Hans".equals(locale.getScript())) return "zh-CN";
        switch (locale.getCountry()) {
            case "TW": case "HK": case "MO": return "zh-TW";
            default: return "zh-CN";
        }
    }

    String server(String key, Object... args) {
        return String.format(Locale.ROOT, languages.get(server).getProperty(key), args);
    }

}
