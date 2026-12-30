declare function afterPack(context: { electronPlatformName: string; appOutDir: string; arch: number; targets: { name: string }[]; packager: { projectDir: string } }): Promise<void>
export = afterPack
