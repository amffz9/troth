import java.util.Properties
import org.jetbrains.intellij.platform.gradle.IntelliJPlatformType
import org.jetbrains.intellij.platform.gradle.TestFrameworkType
import org.jetbrains.intellij.platform.gradle.tasks.PrepareSandboxTask
import org.jetbrains.kotlin.gradle.dsl.JvmTarget

plugins {
    kotlin("jvm") version "2.4.21"
    id("org.jetbrains.intellij.platform") version "2.20.1"
}

group = "troth"
version = providers.gradleProperty("pluginVersion").get()

// A local IDE to build against: TROTH_IDE_PATH, or ide.path in the
// git-ignored local.properties. Without either, PhpStorm is downloaded.
val localProperties = Properties().apply {
    val f = file("local.properties")
    if (f.isFile) f.reader().use { load(it) }
}
val localIde: String? = providers.environmentVariable("TROTH_IDE_PATH").orNull?.takeIf { it.isNotBlank() }
    ?: localProperties.getProperty("ide.path")?.takeIf { it.isNotBlank() }
val platformVersion = providers.gradleProperty("platformVersion").get()

kotlin {
    compilerOptions {
        jvmTarget.set(JvmTarget.JVM_25)
        // No bridges to the platform interfaces' deprecated default methods (the verifier counts them as uses).
        jvmDefault.set(org.jetbrains.kotlin.gradle.dsl.JvmDefaultMode.NO_COMPATIBILITY)
    }
}

java {
    sourceCompatibility = JavaVersion.VERSION_25
    targetCompatibility = JavaVersion.VERSION_25
}

repositories {
    mavenCentral()
    intellijPlatform {
        defaultRepositories()
    }
}

dependencies {
    intellijPlatform {
        if (localIde != null) local(localIde) else phpstorm(platformVersion)
        // Compiled against, declared optional in plugin.xml.
        bundledPlugin("com.jetbrains.php")
        // Tests also run with the bundled SQL support on, the harder case.
        testBundledPlugin("com.intellij.database")
        testFramework(TestFrameworkType.Platform)
        pluginVerifier()
        zipSigner()
    }
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.opentest4j:opentest4j:1.3.0")
}

intellijPlatform {
    instrumentCode = false
    buildSearchableOptions = false
    pluginConfiguration {
        version = project.version.toString()
        ideaVersion {
            sinceBuild = providers.gradleProperty("pluginSinceBuild")
            untilBuild = provider { null }
        }
    }
    pluginVerification {
        ides {
            if (localIde != null) local(file(localIde)) else create(IntelliJPlatformType.PhpStorm, platformVersion)
        }
    }
}

// troth-editor, the small part of Troth the plugin talks through, is built
// for every system and packed into the plugin's bin folder
// (protocol/ExecutableLocator.kt bundledHelper). Needs Go.
val helpers = layout.buildDirectory.dir("helpers")
val buildHelpers = tasks.register<Exec>("buildHelpers") {
    workingDir = rootDir.resolve("../..")
    commandLine("go", "run", "editors/helper/build.go", helpers.get().asFile.absolutePath)
    outputs.dir(helpers)
    outputs.upToDateWhen { false } // Go knows what changed; Gradle is not told
}
// The one that is packed, and that of runIde. The tests bring their own program.
tasks.withType<PrepareSandboxTask>().matching { it.name == "prepareSandbox" || it.name.startsWith("prepareSandbox_runIde") }.configureEach {
    from(buildHelpers) { into(pluginName.map { "$it/bin" }) }
}

tasks.test {
    useJUnit()
    // The stub server runs as its own process from these folders.
    val outputs = sourceSets.main.get().output.classesDirs + sourceSets.test.get().output.classesDirs
    systemProperty("troth.stub.classpath", outputs.joinToString(File.pathSeparator) { it.absolutePath })
    // The end-to-end test builds the Go program from the repository root.
    systemProperty("troth.repo.root", rootDir.resolve("../..").canonicalPath)
    providers.environmentVariable("TROTH_E2E").orNull?.let { systemProperty("troth.e2e", it) }
    testLogging {
        events("passed", "skipped", "failed")
        showStandardStreams = false
        exceptionFormat = org.gradle.api.tasks.testing.logging.TestExceptionFormat.FULL
    }
}
