extra["apiVersion"] = "api-version: '1.18'"

tasks.withType<JavaCompile>().configureEach {
    options.release.set(17)
}
