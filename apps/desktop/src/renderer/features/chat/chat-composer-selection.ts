interface ComposerSelectionEditor {
  update(update: () => void, options: { onUpdate: () => void }): void;
}

/** Runs a side effect only after Lexical has committed a valid menu selection. */
export function commitComposerSelection(
  editor: ComposerSelectionEditor,
  select: () => boolean,
  afterCommit: () => void,
): void {
  let selected = false;
  editor.update(
    () => {
      selected = select();
    },
    {
      onUpdate: () => {
        if (selected) afterCommit();
      },
    },
  );
}
