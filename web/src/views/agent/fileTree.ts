export type FileTreeEntry<T extends { path: string; name: string }> = {
  type: "dir" | "file"
  path: string
  name: string
  depth: number
  file?: T
}

/** 把扁平文件列表整理成可折叠目录树；目录在前、文件在后，同层按中文区域排序。 */
export function buildFileTreeEntries<T extends { path: string; name: string }>(items: T[], collapsed: Set<string>): FileTreeEntry<T>[] {
  type Node = { dirs: Map<string, Node>; files: T[] }
  const root: Node = { dirs: new Map(), files: [] }
  for (const f of items) {
    const parts = f.path.split("/").filter(Boolean)
    let node = root
    for (let i = 0; i < parts.length - 1; i++) {
      const seg = parts[i]
      if (!node.dirs.has(seg)) node.dirs.set(seg, { dirs: new Map(), files: [] })
      node = node.dirs.get(seg)!
    }
    node.files.push(f)
  }
  const out: FileTreeEntry<T>[] = []
  const walk = (node: Node, depth: number, prefix: string) => {
    const dirNames = Array.from(node.dirs.keys()).sort((a, b) => a.localeCompare(b, "zh-CN"))
    for (const d of dirNames) {
      const path = prefix ? `${prefix}/${d}` : d
      out.push({ type: "dir", path, name: d, depth })
      if (!collapsed.has(path)) walk(node.dirs.get(d)!, depth + 1, path)
    }
    const sorted = [...node.files].sort((a, b) => a.name.localeCompare(b.name, "zh-CN"))
    for (const f of sorted) out.push({ type: "file", path: f.path, name: f.name, depth, file: f })
  }
  walk(root, 0, "")
  return out
}

/** 内置技能目录属于工作区基础设施，不当作任务产物展示。 */
export function isBuiltinSkillPath(path: string): boolean {
  return path === "skills" || path.startsWith("skills/") || /^projects\/[^/]+\/skills(\/|$)/.test(path)
}
