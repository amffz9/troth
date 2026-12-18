package troth.jetbrains.completion

import com.intellij.codeInsight.completion.CompletionContributor
import com.intellij.codeInsight.completion.CompletionParameters
import com.intellij.codeInsight.completion.CompletionResultSet
import com.intellij.codeInsight.completion.CompletionType
import com.intellij.codeInsight.completion.PrioritizedLookupElement
import troth.jetbrains.HostContext
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothProjectService
import troth.jetbrains.TrothSettings

/**
 * Adds Troth's names to the IDE's completion in PHP strings and SQL files,
 * when the user has automatic Troth suggestions on for that kind of file
 * (Settings | Tools | Troth). Registered for every language, so it also
 * runs in SQL that the IDE injected into a PHP string; the request is about
 * the host file, so Troth extracts the SQL itself. Nothing else is stopped
 * or disabled.
 */
class TrothCompletionContributor : CompletionContributor() {
    override fun fillCompletionVariants(parameters: CompletionParameters, result: CompletionResultSet) {
        if (parameters.completionType != CompletionType.BASIC) return
        val project = parameters.originalFile.project
        val ctx = HostContext.of(project, parameters.originalFile, parameters.offset, parameters.editor) ?: return
        if (!wanted(ctx)) return
        val service = TrothProjectService.get(project)
        val snap = RequestSnapshot.of(ctx)
        val answer = service.complete(ctx, invoked = !parameters.isAutoPopup) ?: return
        // Never show names for a text that changed while Troth worked.
        if (snap.changed) return
        for (item in answer.items) {
            val prefix = TrothLookup.prefix(item, snap)
            result.withPrefixMatcher(prefix).addElement(PrioritizedLookupElement.withPriority(TrothLookup.element(item, snap), 100.0))
        }
        if (answer.isIncomplete) result.restartCompletionOnAnyPrefixChange()
    }

    companion object {
        /** Automatic suggestions: on for PHP strings and off for SQL files by default. */
        fun wanted(ctx: HostContext): Boolean {
            val settings = TrothSettings.get()
            return when (ctx.language) {
                TrothFiles.SQL -> settings.autoSql
                TrothFiles.PHP -> settings.autoPhp && ctx.inString() != false
                else -> false
            }
        }
    }
}
