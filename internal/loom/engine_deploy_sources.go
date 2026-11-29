package loom

// Published release asset SHA-256 digests from the official GitHub release metadata.
const ollamaGuidedVersion = "v0.40.19"

var ollamaGuidedAssets = map[string]guidedArtifact{
	"ollama-darwin.tgz":               guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-darwin.tgz", "c335802128e9ac33fc0599fa9da661c3d44fbe0dc0176bb6a2f4134386205942", 189225505),
	"ollama-linux-amd64-rocm.tar.zst": guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-linux-amd64-rocm.tar.zst", "a0441f39adf2c4da3e9513ee8f24e088fdcbc6236eef715e5db0fc2c5ba59985", 1059538173),
	"ollama-linux-amd64.tar.zst":      guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-linux-amd64.tar.zst", "8eb99f9dd91c82f4c51a2c891415bfbdf07bd43f627d82514c47dfd613d2070f", 1649689331),
	"ollama-linux-arm64.tar.zst":      guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-linux-arm64.tar.zst", "29e1dd8826628d73c49655b497c70cb3f3c40f7d0d43ca8f8a150a4e6e4dbc72", 1705316386),
	"ollama-windows-amd64-rocm.zip":   guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-windows-amd64-rocm.zip", "135c1538d578c7abb5042e7392f1ce98fbed77cdfaf74a8e586d25bd05806349", 266561816),
	"ollama-windows-amd64.zip":        guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-windows-amd64.zip", "0114b9f103d783b96f14390cf7f11d0fa360040b3ee9941f370fdee503cca308", 1718318809),
	"ollama-windows-arm64.zip":        guidedRelease("ollama/ollama", ollamaGuidedVersion, "ollama-windows-arm64.zip", "8f082879da3dca04b04941f4a1f949a1f5ac760bd4ee94461bae42947492c491", 404875478),
}

const koboldGuidedVersion = "v1.125.1"

var koboldGuidedAssets = map[string]guidedArtifact{
	"koboldcpp-linux-x64":        guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-linux-x64", "9b553b0ddab4af10ca39b20ed125f7673a8bbf048323e4b7c1cbd2f27ad3ac9e", 666620328),
	"koboldcpp-linux-x64-nocuda": guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-linux-x64-nocuda", "bac6758da1a72e04175bf619d32cc09c33b1891b8dd224fd6b8afbc182801397", 110715296),
	"koboldcpp-linux-x64-oldpc":  guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-linux-x64-oldpc", "1847945dd5fcf5df2f4a2f79fd10e04a6ad39309c12997d44434444d4036b35d", 500373784),
	"koboldcpp-mac-arm64":        guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-mac-arm64", "e9599602eb79d57e80c374b4e60130581b118dfd23e88fbbefb45f8014cb18a8", 71239136),
	"koboldcpp-nocuda.exe":       guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-nocuda.exe", "eb2bf8f8ef81745592c8a3d6032676871ffe708e17c6cd3e6698484b8605c5f4", 93204495),
	"koboldcpp-oldpc.exe":        guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp-oldpc.exe", "2f37eaf5f5768307672ee4c5819de4aab16f49c8abdd1f3ea5010c8b88443408", 503702821),
	"koboldcpp.exe":              guidedRelease("LostRuins/koboldcpp", koboldGuidedVersion, "koboldcpp.exe", "7c5b28ef064a8e3671884947bb6814215b6b78d77ac41ee5e44caa71f3d7d5a9", 659164749),
}

const mistralGuidedVersion = "v0.9.5"

var mistralGuidedAssets = map[string]guidedArtifact{
	"mistralrs-cpu-aarch64-unknown-linux-gnu-v8_0.tar.gz":      guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cpu-aarch64-unknown-linux-gnu-v8_0.tar.gz", "9419764cb21c990b7778de62a3a9e23c16bd6c9ee33e7ac5149cf4bd720ecd98", 36307919),
	"mistralrs-cpu-x86_64-pc-windows-msvc.zip":                 guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cpu-x86_64-pc-windows-msvc.zip", "64d567c299a5c97ef265aa0362649aafb968af47706810df640f74fe8ea4702a", 34199612),
	"mistralrs-cpu-x86_64-unknown-linux-gnu.tar.gz":            guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cpu-x86_64-unknown-linux-gnu.tar.gz", "9b542da90b6541abd599ff275e3246fa6e144885bdcd67d1f0aefdba1729f7b5", 36346799),
	"mistralrs-cuda128-sm100-aarch64-unknown-linux-gnu.tar.gz": guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm100-aarch64-unknown-linux-gnu.tar.gz", "5601db708ca3a502435a00c20514aec6d1dde1b1608845ec2880551307292130", 1158337861),
	"mistralrs-cuda128-sm100-x86_64-unknown-linux-gnu.tar.gz":  guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm100-x86_64-unknown-linux-gnu.tar.gz", "55332a462d755951e6d5e298182d78df768e80b608853cf4350f83ca17b696a8", 1121140220),
	"mistralrs-cuda128-sm120-x86_64-unknown-linux-gnu.tar.gz":  guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm120-x86_64-unknown-linux-gnu.tar.gz", "748bace041e639576a2b034cc38e8d536de7135de96d34de6600cebc4bbd9cad", 1118113102),
	"mistralrs-cuda128-sm80-x86_64-unknown-linux-gnu.tar.gz":   guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm80-x86_64-unknown-linux-gnu.tar.gz", "c27d7b94d981349866453e0048187cc770cbdd40dd3d21e81229601c95ba667a", 1118932624),
	"mistralrs-cuda128-sm86-x86_64-unknown-linux-gnu.tar.gz":   guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm86-x86_64-unknown-linux-gnu.tar.gz", "b41878c584d55b3eaa84fee519b8a5bcb88836a602674a62d2931272470875f4", 1118171934),
	"mistralrs-cuda128-sm89-x86_64-unknown-linux-gnu.tar.gz":   guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm89-x86_64-unknown-linux-gnu.tar.gz", "17141ed28b8e4467852e5aa8d5ed829cfffe7cb1a03849bf0faee47e03e6a342", 1095777871),
	"mistralrs-cuda128-sm90-aarch64-unknown-linux-gnu.tar.gz":  guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm90-aarch64-unknown-linux-gnu.tar.gz", "bbbf8989e337828bef8247e61a6821e18dd59c3873483ebd9647ec3e3a0c7547", 1140802500),
	"mistralrs-cuda128-sm90-x86_64-unknown-linux-gnu.tar.gz":   guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda128-sm90-x86_64-unknown-linux-gnu.tar.gz", "91b32d81fc94fc340307986ab426fe64310812487b855c6c244cd68fcc5ce1dc", 1103591704),
	"mistralrs-cuda129-sm121-aarch64-unknown-linux-gnu.tar.gz": guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-cuda129-sm121-aarch64-unknown-linux-gnu.tar.gz", "e340ef815d68834e35137641385dbf0a02e65b08fc3011e21f96050f683e18a6", 1176294182),
	"mistralrs-metal-aarch64-apple-darwin.tar.gz":              guidedRelease("EricLBuehler/mistral.rs", mistralGuidedVersion, "mistralrs-metal-aarch64-apple-darwin.tar.gz", "dcfb2e6c43692e391e3bfa8a0f1e3140447a492d5af0ae00731476eb67641815", 50526033),
}

const lemonadeGuidedVersion = "v2026.48.3"

var lemonadeGuidedAssets = map[string]guidedArtifact{
	"lemonade-embeddable-2026.48.3-macos-arm64.tar.gz":  guidedRelease("lemonade-sdk/lemonade", lemonadeGuidedVersion, "lemonade-embeddable-2026.48.3-macos-arm64.tar.gz", "d0a78d095bd6a4c2403993cf5b65d97acc1b311b72663818609062860a38d8cf", 7180950),
	"lemonade-embeddable-2026.48.3-ubuntu-arm64.tar.gz": guidedRelease("lemonade-sdk/lemonade", lemonadeGuidedVersion, "lemonade-embeddable-2026.48.3-ubuntu-arm64.tar.gz", "c30ddbdf031d7899d619cf1a3cf96e51d55c381879cb2635d48b02a77310acaf", 8728439),
	"lemonade-embeddable-2026.48.3-ubuntu-x64.tar.gz":   guidedRelease("lemonade-sdk/lemonade", lemonadeGuidedVersion, "lemonade-embeddable-2026.48.3-ubuntu-x64.tar.gz", "9552749597fc6bae03f37794bd157d2388cbd488f7ad9bab6098d8918e57470d", 9562298),
	"lemonade-embeddable-2026.48.3-windows-x64.zip":     guidedRelease("lemonade-sdk/lemonade", lemonadeGuidedVersion, "lemonade-embeddable-2026.48.3-windows-x64.zip", "20ae1c153188e039c98fab24e5d98709f8b655860cc1d62dd41e8881e0dae9c7", 6420736),
}

var guidedGGUF = map[string]guidedArtifact{
	"0.5B": hubGuidedArtifact("Qwen/Qwen2.5-0.5B-Instruct-GGUF", "9217f5db79a29953eb74d5343926648285ec7e67", "qwen2.5-0.5b-instruct-q4_k_m.gguf", "74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db", 491400032),
	"1.5B": hubGuidedArtifact("Qwen/Qwen2.5-1.5B-Instruct-GGUF", "91cad51170dc346986eccefdc2dd33a9da36ead9", "qwen2.5-1.5b-instruct-q4_k_m.gguf", "6a1a2eb6d15622bf3c96857206351ba97e1af16c30d7a74ee38970e434e9407e", 1117320736),
	"3B":   hubGuidedArtifact("Qwen/Qwen2.5-3B-Instruct-GGUF", "7dabda4d13d513e3e842b20f0d435c732f172cbe", "qwen2.5-3b-instruct-q4_k_m.gguf", "626b4a6678b86442240e33df819e00132d3ba7dddfe1cdc4fbb18e0a9615c62d", 2104932768),
}

var tabbyGuidedModels = map[string][]guidedArtifact{
	"small": {
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "config.json", "", 1040),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "generation_config.json", "", 239),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "merges.txt", "", 1671853),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "model.safetensors", "96dd8aa6424ea5f829e60fed82ad698d281b53e4e7237130920ea34155c0d112", 908924416),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "tokenizer.json", "aeb13307a71acd8fe81861d94ad54ab689df773318809eed3cbe794b4492dae4", 11422654),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "tokenizer_config.json", "", 9676),
		hubGuidedArtifact("isogen/Qwen3-0.6B-exl3-8bpw-h8", "1769f9132e4f8ed61a17fca85b58f24311aab3a1", "vocab.json", "", 2776833),
	},
	"large": {
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "config.json", "", 1040),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "generation_config.json", "", 239),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "merges.txt", "", 1671853),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "model.safetensors", "5ba0ebdf8560b6fa5b3d08e7cc96a82d3cc3cbff00a72832384fc22dd49ebd37", 2891216176),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "tokenizer.json", "aeb13307a71acd8fe81861d94ad54ab689df773318809eed3cbe794b4492dae4", 11422654),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "tokenizer_config.json", "", 9675),
		hubGuidedArtifact("isogen/Qwen3-4B-exl3-4bpw", "b07e4378eb638db06222e67f5ae766ff39c2d3f2", "vocab.json", "", 2776833),
	},
}

func hubGuidedArtifact(repo, revision, name, digest string, size int64) guidedArtifact {
	return guidedArtifact{file: name, url: "https://huggingface.co/" + repo + "/resolve/" + revision + "/" + name, sha256: digest, size: size}
}
