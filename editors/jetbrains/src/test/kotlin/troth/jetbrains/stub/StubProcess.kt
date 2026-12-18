package troth.jetbrains.stub

import java.io.File
import java.nio.file.Files

/** How tests start the stub server as a process of its own. */
object StubProcess {
    fun classpath(): String {
        val dirs = System.getProperty("troth.stub.classpath") ?: error("troth.stub.classpath is not set; run the tests with Gradle")
        return dirs + File.pathSeparator + kotlinStdlib()
    }

    /** The Kotlin standard library, from wherever the test runtime has it. */
    private fun kotlinStdlib(): String {
        KotlinVersion::class.java.protectionDomain?.codeSource?.location?.let { return File(it.toURI()).path }
        val name = "kotlin/KotlinVersion.class"
        val url = listOfNotNull(KotlinVersion::class.java.classLoader, Thread.currentThread().contextClassLoader, ClassLoader.getSystemClassLoader())
            .firstNotNullOfOrNull { it.getResource(name) } ?: ClassLoader.getSystemResource(name)
        if (url != null && url.protocol == "jar") {
            val file = url.path.substringBefore("!/")
            return File(java.net.URI(file)).path
        }
        val boot = (System.getProperty("java.class.path") ?: "").split(File.pathSeparator)
        return boot.firstOrNull { it.endsWith("util-8.jar") || File(it).name.startsWith("kotlin-stdlib") } ?: error("the Kotlin standard library was not found")
    }

    fun java(): String = File(System.getProperty("java.home"), "bin/java").path

    fun command(log: File): List<String> = listOf(java(), "-cp", classpath(), "troth.jetbrains.stub.StubServerKt", log.path)

    fun newLog(): File = Files.createTempFile("troth-stub", ".log").toFile().also { it.deleteOnExit() }

    /** The log lines so far. */
    fun lines(log: File): List<String> = if (log.exists()) log.readLines() else emptyList()
}
