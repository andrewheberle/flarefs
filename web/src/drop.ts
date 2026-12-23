/** What a drop holds: its files, and whether it held folders, which the app doesn't upload. */
export interface Dropped {
  readonly files: readonly File[];
  readonly folders: boolean;
}

/** Whether a drag brings files from outside the page, rather than its own text or links. */
export function bringsFiles(event: DragEvent): boolean {
  return event.dataTransfer?.types.includes("Files") ?? false;
}

/** The files a drop brings, without any folders, which a browser gives as files it can't read. */
export function droppedFiles(transfer: DataTransfer | null): Dropped {
  const files: File[] = [];
  let folders = false;
  for (const item of transfer?.items ?? []) {
    if (item.kind !== "file") {
      continue;
    }
    if (item.webkitGetAsEntry()?.isDirectory === true) {
      folders = true;
      continue;
    }
    const file = item.getAsFile();
    if (file !== null) {
      files.push(file);
    }
  }
  return { files, folders };
}
