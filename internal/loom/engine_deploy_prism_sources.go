package loom

const (
	prismEngineKind = "prismml-llama.cpp"
	prismTag        = "prism-b12128-d7b2896"
	prismRepo       = "https://github.com/PrismML-Eng/llama.cpp"
	prismRevision   = "d7b28968306207fd176e7ff10796ccb6be607865"
)

// Release digests and model revisions come from the upstream metadata.
var prismReleaseAssets = map[string]guidedArtifact{
	"cudart-llama-bin-win-cuda-12.4-x64":   guidedRelease("PrismML-Eng/llama.cpp", prismTag, "cudart-llama-bin-win-cuda-12.4-x64.zip", "8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6", 391443627),
	"cudart-llama-bin-win-cuda-13.3-x64":   guidedRelease("PrismML-Eng/llama.cpp", prismTag, "cudart-llama-bin-win-cuda-13.3-x64.zip", "1462a050eb4c684921ba51dcc4cc488a036674c3e73e9945ee705b854808d03e", 390970417),
	"cudart-llama-bin-win-cuda-13.4-arm64": guidedRelease("PrismML-Eng/llama.cpp", prismTag, "cudart-llama-bin-win-cuda-13.4-arm64.zip", "642dcde8805b3e3165ca710a5443b3b4044b27d96bd3ee3132473988c9bcb774", 153262407),
	"linux-cuda-12.4-x64":                  guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-linux-cuda-12.4-x64.tar.gz", "0d31cc673f400004533ff407a133d957f7fc322e67457958693f752c6d87d342", 369464173),
	"linux-cuda-12.8-x64":                  guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-linux-cuda-12.8-x64.tar.gz", "d800a807295e73742d4dff7d3aa3a3438d6147882c9b609ef8bacba333bead01", 228535760),
	"linux-cuda-13.3-x64":                  guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-linux-cuda-13.3-x64.tar.gz", "9f3a8d2de2b69936b8ec7c994579ad419cb2918785483d80091b6b2776b880bd", 204301954),
	"macos-arm64":                          guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-macos-arm64.tar.gz", "7072bcece7b2ae5cc97db85b65f4a57d96a4f1b926555bc97cf48d6357b3e532", 13172028),
	"macos-x64":                            guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-macos-x64.tar.gz", "50aa0c304908a12a6ddea723c111bd6abb91fbd6a8ccbb573874f47fb801d14f", 12620946),
	"ubuntu-arm64":                         guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-ubuntu-arm64.tar.gz", "2f292d018686ad5cbba5743dbbcaaf8999fa8acb20a8b376090d91c5e7e8c35c", 15023939),
	"ubuntu-x64":                           guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-ubuntu-x64.tar.gz", "67bdd24e458715fd2fbb128297c44f480b3b4bbea254adf5e571feb3e82c5f53", 19765994),
	"win-cpu-arm64":                        guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-win-cpu-arm64.zip", "e958470735549873af6f660424c20e8d227b1f9842600f91671185396e0f2ef6", 13417568),
	"win-cpu-x64":                          guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-win-cpu-x64.zip", "a6e41db401ce93a28f4a2ed20fb7809455302231dd37037c9f1b4505d33fe00b", 21387846),
	"win-cuda-12.4-x64":                    guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-win-cuda-12.4-x64.zip", "14969ae6831abfc836295e8f4b8e09e686a063b559a8c974412001d9f5ce4f7f", 355011546),
	"win-cuda-13.3-x64":                    guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-win-cuda-13.3-x64.zip", "86c6546685ffe2f0954bac062d0bdb347694a2b5eee6f5ddeb1bbfe82d2be1b6", 198836745),
	"win-cuda-13.4-arm64":                  guidedRelease("PrismML-Eng/llama.cpp", prismTag, "llama-prism-b12128-d7b2896-bin-win-cuda-13.4-arm64.zip", "7cd2f402329cd426bd4ad3a28b7a8e15b62d2760eddfabb7da916fa0592185dd", 182290342),
}

var prismModels = map[string]guidedArtifact{
	"27-PQ2_0-mtp":  hubGuidedArtifact("prism-ml/Ternary-Bonsai-2.5-27B-GGUF", "28a7093cc25bc151cc2b284c5570f12ce343fdcf", "Ternary-Bonsai-2.5-27B-PQ2_0-mtp.gguf", "ededc9fc0a8a6a8dd30914d107b2d2ce7674d789f1d05a1a481f240609aa6c23", 7492338944),
	"27-PQ2_0":      hubGuidedArtifact("prism-ml/Ternary-Bonsai-2.5-27B-GGUF", "28a7093cc25bc151cc2b284c5570f12ce343fdcf", "Ternary-Bonsai-2.5-27B-PQ2_0.gguf", "103a11c94324029d8bae3f8152f30bba414730064cfb77438f8589db72e1aa85", 7253354848),
	"27-PTQ1_0-mtp": hubGuidedArtifact("prism-ml/Ternary-Bonsai-2.5-27B-GGUF", "28a7093cc25bc151cc2b284c5570f12ce343fdcf", "Ternary-Bonsai-2.5-27B-PTQ1_0-mtp.gguf", "e0fc5f3d47b9c926d52677d303b19df356a2376614b3e1cb9973865fc04ca431", 6232818944),
	"27-PTQ1_0":     hubGuidedArtifact("prism-ml/Ternary-Bonsai-2.5-27B-GGUF", "28a7093cc25bc151cc2b284c5570f12ce343fdcf", "Ternary-Bonsai-2.5-27B-PTQ1_0.gguf", "929560ec9d37cf3cadd4b00cc87b51c570082a628dd830b4692dc0b2ed18dbbe", 5993834848),
	"9-PQ2_0":       hubGuidedArtifact("prism-ml/Ternary-Bonsai-2-9B-gguf", "82265ccc78ddaac4700286a35e9badcc32376dd9", "Ternary-Bonsai-2-9B-PQ2_0.gguf", "7a89ab48f5038c704480f60781f9b8d4035351f5f6beb7d11fad80001fde23f9", 2416851840),
	"9-PTQ1_0":      hubGuidedArtifact("prism-ml/Ternary-Bonsai-2-9B-gguf", "82265ccc78ddaac4700286a35e9badcc32376dd9", "Ternary-Bonsai-2-9B-PTQ1_0.gguf", "3561df7ac7d26a71ffa991ac2db740b10841c3a350aa2676ccd3ff5d428b4e8b", 1997486976),
	"4-PQ2_0":       hubGuidedArtifact("prism-ml/Ternary-Bonsai-2-4B-gguf", "50ebba61be85e5be07e8083db468ace0fc1bac43", "Ternary-Bonsai-2-4B-PQ2_0.gguf", "d406b1e912c0d2a4c124ad10bf38a76ae662fdc4d24b176451403dc7b7f30409", 1146465120),
	"4-PTQ1_0":      hubGuidedArtifact("prism-ml/Ternary-Bonsai-2-4B-gguf", "50ebba61be85e5be07e8083db468ace0fc1bac43", "Ternary-Bonsai-2-4B-PTQ1_0.gguf", "56711263ec9a9ffeaa74a3a0e58dece8127cf9268404746c721113ca76994d60", 949549920),
}
