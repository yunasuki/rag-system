# Local models

The proof of concept uses Ollama to serve local language models. The selected
generation model is `qwen3.5:4b`, and the selected embedding model is
`qwen3-embedding:0.6b`. The API uses the embedding model to vectorize a search
question; generation is a later workflow stage.
