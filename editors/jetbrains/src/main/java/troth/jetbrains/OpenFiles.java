package troth.jetbrains;

import com.intellij.openapi.fileEditor.FileEditorManager;
import com.intellij.openapi.project.Project;
import org.jetbrains.annotations.NotNull;

/**
 * The IDE's list of open files, asked for from Java on purpose. Platform 263
 * rewrote FileEditorManager in Kotlin, and Kotlin code compiled against it
 * looks for a companion object that platform 262 (Android Studio) does not
 * have. The static method, which Java calls, is in both.
 */
public final class OpenFiles {
    private OpenFiles() {
    }

    public static @NotNull FileEditorManager of(@NotNull Project project) {
        return FileEditorManager.getInstance(project);
    }
}
