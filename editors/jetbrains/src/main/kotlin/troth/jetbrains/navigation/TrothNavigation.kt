package troth.jetbrains.navigation

import com.intellij.codeInsight.navigation.actions.GotoDeclarationHandler
import com.intellij.model.Pointer
import com.intellij.openapi.application.ReadAction
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.fileEditor.FileEditor
import com.intellij.openapi.fileTypes.PlainTextFileType
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.platform.backend.documentation.DocumentationResult
import com.intellij.platform.backend.documentation.DocumentationTarget
import com.intellij.platform.backend.documentation.DocumentationTargetProvider
import com.intellij.platform.backend.presentation.TargetPresentation
import com.intellij.psi.PsiElement
import com.intellij.psi.PsiFile
import com.intellij.psi.PsiManager
import com.intellij.testFramework.LightVirtualFile
import com.intellij.ui.EditorNotificationPanel
import com.intellij.ui.EditorNotificationProvider
import java.net.URLDecoder
import java.nio.charset.StandardCharsets
import java.util.concurrent.ConcurrentHashMap
import java.util.function.Function
import javax.swing.JComponent
import troth.jetbrains.HostContext
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothProjectService
import troth.jetbrains.actions.TrothNotify
import troth.jetbrains.protocol.Markdown
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/**
 * A database object Troth described, shown read-only. It is never a file on
 * disk and never written anywhere.
 */
class TrothObjectFile(val trothUri: String, name: String, text: String) : LightVirtualFile(name, PlainTextFileType.INSTANCE, text) {
    init {
        isWritable = false
    }

    companion object {
        /** `troth://object/<profile>/<database>/<schema>/<name>` gives `<schema>.<name>`. */
        fun nameOf(uri: String): String {
            val parts = uri.removePrefix("troth://object/").split('/').map { URLDecoder.decode(it.replace("+", "%2B"), StandardCharsets.UTF_8) }
            val schema = parts.getOrNull(2).orEmpty()
            val name = parts.getOrNull(3) ?: uri
            return if (schema.isEmpty()) name else "$schema.$name"
        }
    }
}

/** The object files of a project, one per Troth URI. */
object TrothObjects {
    private val files = ConcurrentHashMap<Pair<Project, String>, TrothObjectFile>()

    /** Fetches the object's text from Troth and returns its read-only file. */
    fun fetch(project: Project, trothUri: String, timeoutMillis: Long = 3000): TrothObjectFile? {
        val service = TrothProjectService.get(project)
        val session = service.session() ?: return null
        val result = service.await(session.objectText(trothUri), timeoutMillis).obj() ?: return null
        val text = result.str("text") ?: return null
        val key = project to trothUri
        val existing = files[key]
        if (existing != null && existing.content.toString() == text) return existing
        return TrothObjectFile(trothUri, TrothObjectFile.nameOf(trothUri), text).also { files[key] = it }
    }

    fun forget(project: Project) {
        files.keys.removeIf { it.first == project }
    }
}

/**
 * Go to Declaration on a table or column: Troth's definition is a
 * `troth://object/...` URI, shown as a read-only file with its text.
 */
class TrothGotoDeclarationHandler : GotoDeclarationHandler {
    override fun getGotoDeclarationTargets(sourceElement: PsiElement?, offset: Int, editor: Editor?): Array<PsiElement>? {
        val file = sourceElement?.containingFile ?: return null
        val project = file.project
        val ctx = HostContext.of(project, file, offset, editor) ?: return null
        if (ctx.inString() == false) return null
        val service = TrothProjectService.get(project)
        if (!service.isReady) return null
        val session = service.session() ?: return null
        val (uri, position) = ReadAction.computeBlocking<Pair<String?, troth.jetbrains.protocol.Position>, RuntimeException> {
            service.ensureOpen(ctx.file) to TrothFiles.position(ctx.document, ctx.offset)
        }
        if (uri == null) return null
        val answer = service.await(session.definition(uri, position), 3000) ?: return null
        val locations = if (answer is List<*>) answer else listOf(answer)
        val targets = locations.mapNotNull { it.obj().str("uri") ?: it.obj().str("targetUri") }
            .filter { it.startsWith("troth://") }
            .mapNotNull { TrothObjects.fetch(project, it) }
            .mapNotNull { PsiManager.getInstance(project).findFile(it) }
        return if (targets.isEmpty()) null else targets.toTypedArray<PsiElement>()
    }
}

/** "Open in Troth" over an object Troth described. */
class TrothObjectNotificationProvider : EditorNotificationProvider {
    override fun collectNotificationData(project: Project, file: VirtualFile): Function<in FileEditor, out JComponent?>? {
        val obj = file as? TrothObjectFile ?: return null
        return Function { editor ->
            EditorNotificationPanel(editor, EditorNotificationPanel.Status.Info).apply {
                text = "Read-only, from Troth: ${obj.name}"
                createActionLabel("Open in Troth") { TrothNotify.openObject(project, obj.trothUri) }
            }
        }
    }
}

/** Troth's hover in SQL files and a program's strings, in the documentation popup. */
class TrothDocumentationTargetProvider : DocumentationTargetProvider {
    override fun documentationTargets(file: PsiFile, offset: Int): List<DocumentationTarget> {
        val project = file.project
        val ctx = HostContext.of(project, file, offset, null) ?: return emptyList()
        if (ctx.inString() == false) return emptyList()
        val service = TrothProjectService.get(project)
        if (!service.isReady) return emptyList()
        val session = service.session() ?: return emptyList()
        val uri = service.ensureOpen(ctx.file) ?: return emptyList()
        val answer = service.await(session.hover(uri, TrothFiles.position(ctx.document, ctx.offset)), 2000) ?: return emptyList()
        val (text, markdown) = Markdown.hoverText(answer) ?: return emptyList()
        val html = if (markdown) Markdown.toHtml(text) else "<pre>" + Markdown.escape(text) + "</pre>"
        return listOf(TrothHoverTarget(html))
    }
}

class TrothHoverTarget(private val html: String) : DocumentationTarget {
    override fun createPointer(): Pointer<out DocumentationTarget> = Pointer.hardPointer(this)

    override fun computePresentation(): TargetPresentation = TargetPresentation.builder("Troth").presentation()

    override fun computeDocumentation(): DocumentationResult = DocumentationResult.documentation(html)

    override fun computeDocumentationHint(): String = html
}
