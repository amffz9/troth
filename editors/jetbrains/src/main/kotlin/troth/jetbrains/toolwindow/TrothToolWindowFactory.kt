package troth.jetbrains.toolwindow

import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.wm.ToolWindow
import com.intellij.openapi.wm.ToolWindowFactory
import com.intellij.ui.content.ContentFactory

/**
 * The button "Troth" on the side bar. The IDE also calls this when it opens
 * with the window still showing, so nothing here may start Troth or the link.
 */
class TrothToolWindowFactory : ToolWindowFactory, DumbAware {
    override fun createToolWindowContent(project: Project, toolWindow: ToolWindow) {
        val panel = TrothToolWindowPanel(project, toolWindow.disposable)
        val content = ContentFactory.getInstance().createContent(panel, null, false)
        content.setPreferredFocusedComponent { panel.focusTarget }
        toolWindow.contentManager.addContent(content)
    }
}
