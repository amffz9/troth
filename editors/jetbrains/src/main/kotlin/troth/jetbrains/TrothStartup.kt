package troth.jetbrains

import com.intellij.openapi.application.readAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.startup.ProjectActivity

/** Starts listening when a project opens; the proxy starts once a file Troth reads is open. */
class TrothStartup : ProjectActivity {
    override suspend fun execute(project: Project) {
        val service = TrothProjectService.get(project)
        val files = readAction { OpenFiles.of(project).openFiles.filter { TrothFiles.isTrothFile(it) } }
        if (files.isEmpty()) return
        for (f in files) service.ensureOpen(f)
        service.ensureStarted()
    }
}
