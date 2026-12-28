package troth.jetbrains.protocol

import java.nio.file.Path
import java.nio.file.Paths

/**
 * Finds the program to talk to, following internal/editor/README.md "Starting
 * the proxy": the application-level setting first, then troth-editor, the
 * small part of Troth this plugin carries, then the default install locations
 * of Troth, then the user's PATH. Nothing found in a project is ever used:
 * a relative PATH entry, or one inside an open project, is skipped, and the
 * project's files are never looked at.
 */
class ExecutableLocator(
    private val env: (String) -> String?,
    private val osName: String,
    private val isFile: (Path) -> Boolean,
) {
    sealed class Result {
        data class Found(val path: Path, val source: String) : Result() {
            /** troth-editor, which is started as it is; Troth itself is started as `troth editor`. */
            val helper: Boolean get() = path.fileName.toString().startsWith(HELPER, ignoreCase = true)
        }

        data class NotFound(val reason: String) : Result()
    }

    /** Every path probed, in order; for tests and for the "not found" message. */
    val probed = mutableListOf<Path>()

    private val windows get() = osName.startsWith("Windows", ignoreCase = true)
    private val mac get() = osName.startsWith("Mac", ignoreCase = true)

    /** bundled is the plugin's own troth-editor (bundledHelper), if it has one for this system. */
    fun locate(settingPath: String?, projectRoots: Collection<Path>, bundled: Path? = null): Result {
        val roots = projectRoots.map { it.toAbsolutePath().normalize() }
        val configured = settingPath?.trim().orEmpty()
        if (configured.isNotEmpty()) {
            val p = try {
                Paths.get(configured)
            } catch (_: Exception) {
                return Result.NotFound("The Troth path in Settings is not a valid path.")
            }
            if (!p.isAbsolute) return Result.NotFound("The Troth path in Settings must be absolute.")
            if (inside(p, roots)) return Result.NotFound("The Troth path in Settings is inside a project; Troth is never started from a project.")
            probed.add(p)
            return if (isFile(p)) Result.Found(p, "settings") else Result.NotFound("The Troth path in Settings does not exist: $p")
        }
        if (bundled != null && !inside(bundled, roots)) {
            probed.add(bundled)
            if (isFile(bundled)) return Result.Found(bundled, "plugin")
        }
        for (p in defaults()) {
            if (inside(p, roots)) continue
            probed.add(p)
            if (isFile(p)) return Result.Found(p, "default location")
        }
        val path = env("PATH") ?: env("Path") ?: ""
        val names = if (windows) listOf("troth.exe") else listOf("troth")
        for (entry in path.split(if (windows) ';' else ':')) {
            val dir = entry.trim().removeSurrounding("\"")
            if (dir.isEmpty()) continue
            val d = try {
                Paths.get(dir)
            } catch (_: Exception) {
                continue
            }
            if (!d.isAbsolute || inside(d, roots)) continue
            for (n in names) {
                val p = d.resolve(n)
                probed.add(p)
                if (isFile(p)) return Result.Found(p, "PATH")
            }
        }
        return Result.NotFound("This plugin has no troth-editor for this system, and Troth was not found. Install Troth, or set its path in Settings | Tools | Troth.")
    }

    private fun defaults(): List<Path> {
        val out = mutableListOf<Path>()
        when {
            windows -> {
                env("LOCALAPPDATA")?.takeIf { it.isNotBlank() }?.let { out.add(Paths.get(it, "Programs", "Troth", "troth.exe")) }
                env("ProgramFiles")?.takeIf { it.isNotBlank() }?.let { out.add(Paths.get(it, "Troth", "troth.exe")) }
            }
            mac -> out.add(Paths.get("/Applications/Troth.app/Contents/MacOS/troth"))
        }
        return out.filter { it.isAbsolute }
    }

    private fun inside(p: Path, roots: List<Path>): Boolean {
        val n = p.toAbsolutePath().normalize()
        // Windows paths compare without regard to case.
        return roots.any { r -> n.startsWith(r) }
    }

    companion object {
        private const val HELPER = "troth-editor"

        /**
         * Where the plugin keeps troth-editor for a system, as
         * editors/helper/build.go lays it out: bin/<system>-<processor>/.
         * Null for a system it is not built for. osName and arch are Java's
         * os.name and os.arch.
         */
        fun bundledHelper(pluginRoot: Path, osName: String, arch: String): Path? {
            val system = when {
                osName.startsWith("Windows", ignoreCase = true) -> "windows"
                osName.startsWith("Mac", ignoreCase = true) -> "darwin"
                osName.startsWith("Linux", ignoreCase = true) -> "linux"
                else -> return null
            }
            val processor = when (arch.lowercase()) {
                "amd64", "x86_64" -> "amd64"
                "aarch64", "arm64" -> "arm64"
                else -> return null
            }
            return pluginRoot.resolve("bin").resolve("$system-$processor").resolve(if (system == "windows") "$HELPER.exe" else HELPER)
        }

        fun system(): ExecutableLocator = ExecutableLocator(System::getenv, System.getProperty("os.name") ?: "", { java.nio.file.Files.isRegularFile(it) })
    }
}
