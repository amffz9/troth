package troth.jetbrains.highlight

import com.intellij.ide.plugins.PluginManagerCore
import com.intellij.openapi.Disposable
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.application.ReadAction
import com.intellij.openapi.editor.DefaultLanguageHighlighterColors as Colors
import com.intellij.openapi.editor.Document
import com.intellij.openapi.editor.colors.TextAttributesKey
import com.intellij.openapi.editor.impl.DocumentMarkupModel
import com.intellij.openapi.editor.markup.HighlighterLayer
import com.intellij.openapi.editor.markup.HighlighterTargetArea
import com.intellij.openapi.editor.markup.RangeHighlighter
import com.intellij.openapi.extensions.PluginId
import com.intellij.openapi.fileTypes.LanguageFileType
import com.intellij.openapi.fileTypes.PlainTextLanguage
import com.intellij.openapi.project.Project
import com.intellij.openapi.util.Key
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.util.Alarm
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothSettings
import troth.jetbrains.protocol.ColouredRange
import troth.jetbrains.protocol.SemanticTokens
import troth.jetbrains.protocol.TrothSession

/**
 * Colours the SQL of open documents with what Troth says of them: keywords,
 * text, numbers, comments, in a SQL file and in SQL inside a program's strings.
 *
 * Troth reads the text only, so this works in a folder nobody has approved
 * and while Troth's window is closed. The colours are the IDE's own for
 * keywords, strings and so on, laid over the document, so they follow the
 * colour scheme and need no language of Troth's.
 *
 * [TrothProjectService] calls [colour] when a document was opened or changed.
 * A change asks again after a short pause; an answer for a text that has
 * changed meanwhile is dropped.
 */
class TrothColours(private val project: Project, parent: Disposable) {
    private val alarm = Alarm(Alarm.ThreadToUse.POOLED_THREAD, parent)
    private val waiting = ConcurrentHashMap<String, Runnable>()

    /** Asks Troth for the colours of a document soon, in place of an earlier asking for it. */
    fun colour(session: TrothSession, uri: String, file: VirtualFile, document: Document) {
        val ask = Runnable { ask(session, uri, file, document) }
        waiting.put(uri, ask)?.let { alarm.cancelRequest(it) }
        alarm.addRequest(ask, PAUSE_MILLIS)
    }

    /** Takes Troth's colours off a document, as when the setting says so. */
    fun clear(document: Document) = onUiThread { show(document, emptyList()) }

    private fun ask(session: TrothSession, uri: String, file: VirtualFile, document: Document) {
        if (project.isDisposed || session.rpc.isClosed) return
        if (session.tokenTypes.isEmpty() || !wanted(project, file)) {
            clear(document)
            return
        }
        val text = ReadAction.computeBlocking<CharSequence, RuntimeException> { document.immutableCharSequence }
        val stamp = document.modificationStamp
        val answer = try {
            session.semanticTokens(uri).future.get(ANSWER_MILLIS, TimeUnit.MILLISECONDS)
        } catch (_: Exception) {
            return // no answer: the colours stay as they are
        }
        val ranges = SemanticTokens.decode(text, SemanticTokens.dataOf(answer), session.tokenTypes)
        onUiThread { if (document.modificationStamp == stamp) show(document, ranges) }
    }

    private fun onUiThread(action: () -> Unit) =
        ApplicationManager.getApplication().invokeLater({ action() }, project.disposed)

    private fun show(document: Document, ranges: List<ColouredRange>) {
        val markup = DocumentMarkupModel.forDocument(document, project, true)
        document.getUserData(SHOWN)?.forEach { markup.removeHighlighter(it) }
        val shown = ranges.mapNotNull { range ->
            val key = KEYS[range.type] ?: return@mapNotNull null
            markup.addRangeHighlighter(key, range.start, range.end, LAYER, HighlighterTargetArea.EXACT_RANGE)
        }
        document.putUserData(SHOWN, shown)
    }

    companion object {
        private const val PAUSE_MILLIS = 120
        private const val ANSWER_MILLIS = 3000L

        /** Over the file's own syntax colours, such as those of a PHP string; under warnings and errors. */
        private const val LAYER = HighlighterLayer.ADDITIONAL_SYNTAX

        private val SHOWN = Key.create<List<RangeHighlighter>>("troth.colours")

        /** The IDE's colour for each of Troth's token types (internal/editor/lsp/highlight.go). */
        private val KEYS: Map<String, TextAttributesKey> = mapOf(
            "class" to Colors.CLASS_NAME, // a table or view the database has
            "property" to Colors.INSTANCE_FIELD, // a column of one
            "keyword" to Colors.KEYWORD,
            "string" to Colors.STRING,
            "number" to Colors.NUMBER,
            "comment" to Colors.LINE_COMMENT,
            "operator" to Colors.OPERATION_SIGN,
            "variable" to Colors.LOCAL_VARIABLE,
            "function" to Colors.FUNCTION_CALL,
            "type" to Colors.CLASS_REFERENCE,
        )

        private val DATABASE_PLUGIN = PluginId.getId("com.intellij.database")

        /** The highlighters Troth has put on a document, for tests. */
        fun shownOn(document: Document): List<RangeHighlighter> = document.getUserData(SHOWN) ?: emptyList()

        /**
         * Whether Troth colours this file, by the setting. Left to itself it
         * does where the IDE does not: a SQL file the IDE shows as plain
         * text, and a program when the IDE's database support, which colours SQL
         * in strings, is off.
         */
        fun wanted(project: Project, file: VirtualFile): Boolean = when (TrothSettings.get().colour) {
            TrothSettings.COLOUR_ALWAYS -> true
            TrothSettings.COLOUR_NEVER -> false
            else -> when (TrothFiles.languageOf(file)) {
                TrothFiles.SQL -> isPlainText(file)
                null -> false
                else -> !ideHasSqlSupport()
            }
        }

        private fun isPlainText(file: VirtualFile): Boolean {
            val language = (file.fileType as? LanguageFileType)?.language ?: return true
            return language == PlainTextLanguage.INSTANCE
        }

        /** Whether the IDE's database support, which knows SQL, is installed and on. */
        fun ideHasSqlSupport(): Boolean {
            val plugin = PluginManagerCore.getPlugin(DATABASE_PLUGIN) ?: return false
            return !PluginManagerCore.isDisabled(plugin.pluginId)
        }
    }
}
