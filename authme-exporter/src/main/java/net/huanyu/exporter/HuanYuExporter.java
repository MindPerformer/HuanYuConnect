package net.huanyu.exporter;

import org.bukkit.command.Command;
import org.bukkit.command.CommandSender;
import org.bukkit.configuration.ConfigurationSection;
import org.bukkit.plugin.Plugin;
import org.bukkit.plugin.java.JavaPlugin;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Locale;

public final class HuanYuExporter extends JavaPlugin {
    private boolean busy;
    private Messages messages;

    @Override public void onEnable() {
        saveDefaultConfig();
        messages = new Messages(getConfig().getString("language"));
        getCommand("huanyuexport").setDescription(messages.server("command.huanyuexport"));
        try {
            Files.createDirectories(getDataFolder().toPath().resolve("offline"));
        } catch (IOException failure) {
            getLogger().severe(messages.server("export.input"));
            getServer().getPluginManager().disablePlugin(this);
        }
    }

    @Override public boolean onCommand(CommandSender sender, Command command, String label, String[] args) {
        if (sender != getServer().getConsoleSender()) return true;
        boolean legacyConfirmed = args.length == 2 && "--legacy-no-2fa".equals(args[1]);
        if (args.length != 1 && !legacyConfirmed) {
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
        // Read only non-secret metadata via Bukkit on the primary thread. Never connect to AuthMe's live data source.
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
        settings.table = config.getString("DataSource.mySQLTablename", settings.table);
        settings.name = config.getString("DataSource.mySQLColumnName", settings.name);
        settings.realName = config.getString("DataSource.mySQLRealName", settings.realName);
        settings.uuid = config.getString("DataSource.mySQLPlayerUUID", settings.uuid);
        settings.verifier = config.getString("DataSource.mySQLColumnPassword", settings.verifier);
        settings.salt = config.getString("DataSource.mySQLColumnSalt", config.getString("ExternalBoardOptions.mySQLColumnSalt", ""));
        settings.factor = config.getString("DataSource.mySQLtotpKey", settings.factor);
        Path directory = getDataFolder().toPath();
        String file = args[0];
        busy = true;
        getServer().getScheduler().runTaskAsynchronously(this, () -> {
            try {
                MigrationPackage pack = new MigrationPackage(directory, settings);
                OfflineBackup.read(directory, file, settings, pack);
                Path result = pack.finish(directory);
                getLogger().info(messages.server("export.done", pack.count(), result.getFileName()));
            } catch (OfflineBackup.InvalidInput e) {
                getLogger().severe(messages.server("export.input"));
            } catch (Exception | LinkageError failure) {
                // Never print SQL or provider exceptions; they may contain record data.
                getLogger().severe(messages.server("export.failed"));
            } finally {
                getServer().getScheduler().runTask(this, () -> busy = false);
            }
        });
        return true;
    }
}
