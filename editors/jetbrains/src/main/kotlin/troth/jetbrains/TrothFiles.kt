package troth.jetbrains

import com.intellij.injected.editor.DocumentWindow
import com.intellij.injected.editor.EditorWindow
import com.intellij.lang.injection.InjectedLanguageManager
import com.intellij.openapi.editor.Document
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.extensions.ExtensionPointName
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileTypes.PlainTextLanguage
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.TextRange
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.psi.PsiDocumentManager
import com.intellij.psi.PsiFile
import troth.jetbrains.protocol.FileUris
import troth.jetbrains.protocol.Position

/** The files Troth reads (internal/editor/lsp/extract.go languageOf). */
object TrothFiles {
    const val SQL = "sql"
    const val PHP = "php"

    private val sqlExtensions = setOf("sql")
    private val phpExtensions = setOf("php", "phtml", "inc")

    /** The other languages whose strings may hold SQL, by file extension. */
    private val codeExtensions = mapOf(
        "java" to "java", "kt" to "kotlin", "kts" to "kotlin", "cs" to "csharp", "csx" to "csharp",
        "js" to "javascript", "mjs" to "javascript", "cjs" to "javascript", "jsx" to "javascript",
        "ts" to "typescript", "mts" to "typescript", "cts" to "typescript", "tsx" to "typescript",
        "py" to "python", "pyi" to "python", "go" to "go",
    )

    /** `sql`, `php`, `java` and so on, or null for a file Troth does not read. */
    fun languageOf(file: VirtualFile?): String? {
        if (file == null || file.isDirectory) return null
        val ext = file.extension?.lowercase()
        val type = file.fileType.name.lowercase()
        return when {
            ext in sqlExtensions || type == "sql" -> SQL
            ext in phpExtensions || type == "php" -> PHP
            else -> codeExtensions[ext]
        }
    }

    /** Whether [language] is a program's in which SQL is the exception, unlike a SQL or PHP file. */
    fun isCode(language: String?): Boolean = language != null && language != SQL && language != PHP

    /** Only files on disk have a place Troth can bind. */
    fun isTrothFile(file: VirtualFile?): Boolean = file != null && file.isInLocalFileSystem && languageOf(file) != null

    fun uri(file: VirtualFile): String = FileUris.fromPath(file.path)

    fun position(document: Document, offset: Int): Position {
        val at = offset.coerceIn(0, document.textLength)
        val line = document.getLineNumber(at)
        return Position(line, at - document.getLineStartOffset(line))
    }
}

/**
 * Where a request is about, in the file on disk: an injected fragment (SQL
 * the IDE injected into a string, for example) is mapped to its host, so
 * Troth always sees the whole file, as it does from VS Code.
 */
class HostContext(
    val project: Project,
    val file: VirtualFile,
    val psiFile: PsiFile?,
    val document: Document,
    val editor: Editor?,
    val offset: Int,
    val language: String,
) {
    val uri: String get() = TrothFiles.uri(file)

    /** In a program: inside a string literal, outside one, or null when the IDE cannot say. */
    fun inString(): Boolean? {
        if (language == TrothFiles.SQL) return true
        val psi = psiFile ?: return null
        if (language != TrothFiles.PHP) return TrothStrings.isString(psi, offset)
        val locators = TrothStringLocator.EP_NAME.extensionList
        if (locators.isEmpty()) return null
        return locators.any { it.stringAt(psi, offset) != null }
    }

    companion object {
        fun of(project: Project, file: PsiFile, offset: Int, editor: Editor?): HostContext? {
            val ilm = InjectedLanguageManager.getInstance(project)
            var hostPsi: PsiFile = file
            var hostOffset = offset
            if (ilm.isInjectedFragment(file)) {
                hostPsi = ilm.getTopLevelFile(file) ?: return null
                hostOffset = ilm.injectedToHost(file, offset)
            }
            val original = hostPsi.originalFile
            val vf = original.virtualFile ?: hostPsi.viewProvider.virtualFile
            val lang = TrothFiles.languageOf(vf) ?: return null
            if (!vf.isInLocalFileSystem) return null
            val document = FileDocumentManager.getInstance().getDocument(vf) ?: PsiDocumentManager.getInstance(project).getDocument(original) ?: return null
            val hostEditor = editor?.let { (it as? EditorWindow)?.delegate ?: it }
            return HostContext(project, vf, original, document, hostEditor, hostOffset.coerceIn(0, document.textLength), lang)
        }

        fun ofEditor(project: Project, editor: Editor): HostContext? {
            val host = (editor as? EditorWindow)?.delegate ?: editor
            val vf = FileDocumentManager.getInstance().getFile(host.document) ?: return null
            val lang = TrothFiles.languageOf(vf) ?: return null
            if (!vf.isInLocalFileSystem) return null
            val psi = PsiDocumentManager.getInstance(project).getPsiFile(host.document)
            return HostContext(project, vf, psi, host.document, host, host.caretModel.offset, lang)
        }

        /** Maps an offset of [document] (an injected one, perhaps) to its host. */
        fun hostOffset(document: Document, offset: Int): Int = (document as? DocumentWindow)?.injectedToHost(offset) ?: offset

        fun hostDocument(document: Document): Document = (document as? DocumentWindow)?.delegate ?: document
    }
}

/**
 * Whether the IDE reads a place in a program as part of a string, told by the
 * name its parser gives the element there: every language support names its
 * string elements so, and none of them has to be compiled against.
 */
object TrothStrings {
    private val stringWords = listOf("string", "text_block", "quote", "template", "escape")

    /** Null where the IDE has no parser for the file, or hides what it reads (C# in Rider). */
    fun isString(file: PsiFile, offset: Int): Boolean? {
        val language = file.language
        if (language == PlainTextLanguage.INSTANCE || language.id == "textmate" || TrothFiles.languageOf(file.virtualFile) == "csharp") return null
        val element = file.findElementAt(offset) ?: return false
        return isStringElement(element.node?.elementType?.toString() ?: return null)
    }

    fun isStringElement(name: String): Boolean = stringWords.any { name.contains(it, ignoreCase = true) }
}

/**
 * Tells whether an offset of a file lies in a string literal. The PHP
 * support provides one; the SQL extraction itself is Troth's.
 */
interface TrothStringLocator {
    /** The range of the string literal at [offset], or null. */
    fun stringAt(file: PsiFile, offset: Int): TextRange?

    companion object {
        val EP_NAME = ExtensionPointName<TrothStringLocator>("troth.editor.stringLocator")
    }
}
