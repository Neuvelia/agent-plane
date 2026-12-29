declare function afterPack(context: { electronPlatformName: string; appOutDir: string; arch: number; targets: { name: string }[] }): Promise<void>
export = afterPack
