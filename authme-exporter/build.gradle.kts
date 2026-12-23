import com.github.jengelman.gradle.plugins.shadow.tasks.ShadowJar

plugins {
    id("com.gradleup.shadow") version "8.3.11" apply false
}

subprojects {
    apply(plugin = "java")
    apply(plugin = "com.gradleup.shadow")

    group = "net.huanyu"
    version = "1.0.0"

    repositories {
        mavenCentral()
        maven("https://hub.spigotmc.org/nexus/content/repositories/snapshots/")
    }

    dependencies {
        "compileOnly"("org.spigotmc:spigot-api:1.12.2-R0.1-SNAPSHOT") {
            isTransitive = false
        }
        "implementation"("com.nimbusds:nimbus-jose-jwt:10.11.1")
        "implementation"("com.google.code.gson:gson:2.13.2")
    }

    extensions.configure<JavaPluginExtension> {
        sourceSets.named("main") {
            java.setSrcDirs(listOf(rootProject.file("src/main/java")))
            resources.setSrcDirs(listOf(rootProject.file("src/main/resources")))
        }
        sourceSets.named("test") {
            java.setSrcDirs(listOf(rootProject.file("src/test/java")))
        }
    }

    tasks.withType<JavaCompile>().configureEach {
        options.encoding = "UTF-8"
    }

    tasks.named<ProcessResources>("processResources") {
        val apiVersion = (findProperty("apiVersion") as String?) ?: ""
        inputs.property("version", project.version)
        inputs.property("apiVersion", apiVersion)
        filesMatching("plugin.yml") {
            expand(
                "version" to project.version,
                "apiVersion" to apiVersion
            )
        }
    }

    tasks.named<ShadowJar>("shadowJar") {
        archiveBaseName.set("HuanYuExporter-${project.name}")
        archiveClassifier.set("")
        archiveVersion.set("")
        destinationDirectory.set(rootProject.layout.buildDirectory.dir("libs"))
        relocate("com.google.gson", "net.huanyu.privateapi.gson")
        relocate("com.nimbusds", "net.huanyu.privateapi.nimbus")
        exclude("META-INF/versions/**")
        exclude("module-info.class")
        exclude("META-INF/*.SF")
        exclude("META-INF/*.RSA")
        exclude("META-INF/*.DSA")
    }

    tasks.named("build") {
        dependsOn(tasks.named("shadowJar"))
    }
}
