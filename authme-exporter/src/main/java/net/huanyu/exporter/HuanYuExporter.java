package net.huanyu.exporter;

import org.bukkit.command.Command;
import org.bukkit.command.CommandSender;
import org.bukkit.configuration.ConfigurationSection;
import org.bukkit.plugin.Plugin;
import org.bukkit.plugin.java.JavaPlugin;

import java.nio.file.Path;
import java.util.Locale;

public final class HuanYuExporter extends JavaPlugin {
    private boolean busy;
    private Messages messages;

    @Override public void onEnable() {
        saveDefaultConfig();
        messages = new Messages(getConfig().getString("language"));
        getCommand("huanyuexport").setDescription(messages.server("command.huanyuexport"));
    }

    @Override public boolean onCommand(CommandSender sender, Command command, String label, String[] args) {
        if (sender != getServer().getConsoleSender()) return true;
        boolean legacyConfirmed = args.length == 1 && "--legacy-no-2fa".equals(args[0]);
        if (args.length != 0 && !legacyConfirmed) {
            sender.sendMessage(messages.server("export.usage"));
            return true;
        }
        if (busy || !getServer().getOnlinePlayers().isEmpty()) {
            sender.sendMessage(messages.server("export.busy"));
            return true;
        }
        Plugin authme = getServer().getPluginManager().getPlugin("AuthMe");
        if (authme == null || !authme.isEnabled()) {
            sender.sendMessage(messages.server("export.failed"));
            return true;
        }
        ConfigurationSection config = authme.getConfig();
        BackupSettings settings = new BackupSettings();
        settings.version = authme.getDescription().getVersion();
        settings.algorithm = config.getString("settings.security.passwordHash", "UNKNOWN").toUpperCase(Locale.ROOT);
        settings.registration = config.getString("settings.registration.type", "PASSWORD").toUpperCase(Locale.ROOT);
        for (String legacy : config.getStringList("settings.security.legacyHashes")) {
            settings.legacy.add(legacy.toUpperCase(Locale.ROOT));
        }
        settings.legacyConfirmed = legacyConfirmed;
        if (legacyConfirmed && !settings.verifiedLegacySource()) {
            sender.sendMessage(messages.server("export.usage"));
            return true;
        }
        settings.iterations = config.getInt("settings.security.pbkdf2Rounds", 0);
        final Object dataSource;
        try {
            dataSource = AuthMeReflect.findDataSource(authme);
        } catch (Exception | LinkageError failure) {
            sender.sendMessage(messages.server("export.failed"));
            return true;
        }
        Path directory = getDataFolder().toPath();
        busy = true;
        getServer().getScheduler().runTaskAsynchronously(this, () -> {
            try {
                MigrationPackage pack = new MigrationPackage(directory, settings);
                AuthMeReflect.read(dataSource, settings, pack);
                Path result = pack.finish(directory);
                getLogger().info(messages.server("export.done", pack.count(), result.getFileName()));
            } catch (Exception | LinkageError failure) {
                // Never print AuthMe or provider exceptions; they may contain record data.
                getLogger().severe(messages.server("export.failed"));
            } finally {
                getServer().getScheduler().runTask(this, () -> busy = false);
            }
        });
        return true;
    }
}
